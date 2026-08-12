package com.vidi.android.worker

import android.os.SystemClock
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

/**
 * Service-lifetime DNS fail-open controller.
 *
 * Owns:
 *   - the [DnsCircuitBreaker] state machine
 *   - the typed [VidiDoHGateway] (user queries + probes)
 *   - the [RawDnsFallbackResolver] for degraded user queries
 *   - the [UnderlyingNetworkProvider]
 *   - ONE service-lifetime background probe loop (never one per tunnel)
 *
 * [handleUserDns] returns the raw DNS payload to answer with, or null when
 * the query failed closed and the caller must answer SERVFAIL (built from
 * its own query payload through its own generation-owned runtime).
 */
internal class DnsFailOpenController(
    private val dohGateway: VidiDoHGateway,
    private val fallbackResolver: RawDnsFallbackResolver,
    private val networkProvider: UnderlyingNetworkProvider,
    private val breaker: DnsCircuitBreaker,
    private val scope: CoroutineScope,
    private val clock: MonotonicClock = MonotonicClock { SystemClock.elapsedRealtime() },
    private val onProtectionChanged: (DnsFailOpenController) -> Unit = {},
    private val localIdentityPresent: () -> Boolean = { true },
) {
    companion object {
        const val DNS_PROTECTION_MONITORED = "monitored"
        const val DNS_PROTECTION_DEGRADED = "degraded"
        const val HEARTBEAT_REPORT_DEBOUNCE_MS = 10_000L
    }

    /** Coarse diagnostic sink; production logs, JVM tests no-op. */
    internal class Logger {
        internal fun i(message: String) = System.out.println("[VidiDnsFailOpen] $message")
        internal fun w(message: String) = System.out.println("[VidiDnsFailOpen] $message")
    }

    private val _dnsProtection = MutableStateFlow(DNS_PROTECTION_MONITORED)
    val dnsProtection: StateFlow<String> = _dnsProtection.asStateFlow()

    private var probeJob: Job? = null
    private var lastProtectionReportMs = 0L

    /** Injectable coarse diagnostic sink (production logs, tests capture). */
    private val logger = Logger()

    init {
        breaker.onTransition = { _, next ->
            _dnsProtection.value = if (next == DnsCircuitBreaker.State.MONITORED) {
                DNS_PROTECTION_MONITORED
            } else {
                DNS_PROTECTION_DEGRADED
            }
            reportTransition(next)
        }
    }

    private fun reportTransition(next: DnsCircuitBreaker.State) {
        val now = clock.elapsedMillis()
        if (now - lastProtectionReportMs < HEARTBEAT_REPORT_DEBOUNCE_MS) return
        lastProtectionReportMs = now
        when (next) {
            DnsCircuitBreaker.State.MONITORED -> {
                logger.i("DNS protection recovered to monitored")
                onProtectionChanged(this)
            }
            DnsCircuitBreaker.State.DEGRADED -> {
                logger.w("DNS protection degraded (reason=${breaker.lastEligibleReason}): using underlying-network fallback")
                onProtectionChanged(this)
            }
            DnsCircuitBreaker.State.RECOVERING -> {
                logger.i("DNS protection recovering: probes succeeded, awaiting real user query")
            }
        }
    }

    /**
     * Starts the network provider and the single service-lifetime probe
     * loop. Circuit state starts MONITORED (fresh service/process start).
     */
    fun start() {
        breaker.resetToMonitored()
        _dnsProtection.value = DNS_PROTECTION_MONITORED
        networkProvider.start()
        startProbeLoop()
    }

    fun stop() {
        probeJob?.cancel()
        probeJob = null
        networkProvider.stop()
    }

    fun onNetworkChange() {
        networkProvider.onNetworkChanged()
        breaker.onNetworkChange()
    }

    fun resetForServiceStart() {
        breaker.resetToMonitored()
        _dnsProtection.value = DNS_PROTECTION_MONITORED
    }

    // ── User query routing ───────────────────────────────────────────────────

    /**
     * Routes one intercepted user DNS query and returns the raw DNS payload
     * to answer with, or null for fail-closed (caller builds SERVFAIL).
     */
    suspend fun handleUserDns(dnsPayload: ByteArray): ByteArray? {
        // DEGRADED: straight to fallback, no Vidi attempt, no per-query
        // timeout, no failure counting.
        if (breaker.shouldUseFallback()) {
            return fallbackFor(dnsPayload)
        }

        // RECOVERING: exactly one query may become the recovery trial; other
        // concurrent queries keep using fallback while the trial is in flight.
        if (breaker.tryClaimRecoveryTrial()) {
            val outcome = dohGateway.query(dnsPayload)
            val state = breaker.onUserVidiOutcome(outcome)
            return when (outcome) {
                is DohCallOutcome.Success -> outcome.rawDnsResponse
                is DohCallOutcome.EligibleInfrastructure -> {
                    if (state == DnsCircuitBreaker.State.DEGRADED) {
                        fallbackFor(dnsPayload)
                    } else {
                        null
                    }
                }
                is DohCallOutcome.FailClosed -> null
            }
        }

        // While a recovery trial is running, all OTHER queries keep using
        // fallback: they must never pile onto Vidi or re-timeout the user.
        if (breaker.shouldUseFallback()) {
            return fallbackFor(dnsPayload)
        }

        // Normal MONITORED path.
        val outcome = dohGateway.query(dnsPayload)
        return when (outcome) {
            is DohCallOutcome.Success -> {
                breaker.onUserVidiOutcome(outcome)
                outcome.rawDnsResponse
            }
            is DohCallOutcome.EligibleInfrastructure -> {
                val state = breaker.onUserVidiOutcome(outcome)
                if (state == DnsCircuitBreaker.State.DEGRADED) {
                    // The query that officially opened the circuit is served
                    // through fallback instead of SERVFAIL.
                    fallbackFor(dnsPayload)
                } else {
                    null
                }
            }
            is DohCallOutcome.FailClosed -> {
                breaker.onUserVidiOutcome(outcome)
                null
            }
        }
    }

    private suspend fun fallbackFor(dnsPayload: ByteArray): ByteArray? {
        // The emergency fallback is only legitimate while the device still
        // holds a local identity. If the identity disappears while degraded
        // (local unenrollment), fallback is disabled immediately: an
        // unenrolled device must never keep resolving unfiltered DNS.
        if (!localIdentityPresent()) {
            logger.w("local device identity lost while degraded; disabling emergency fallback")
            breaker.onProbeOutcome(DohCallOutcome.FailClosed(statusCode = 0))
            return null
        }
        breaker.recordFallbackQuery()
        val network = networkProvider.currentUnderlyingNetwork()
            ?: return null
        if (!networkProvider.isValidUnderlying(network)) {
            logger.w("refusing stale VPN/unusable network for fallback")
            return null
        }
        val answer = try {
            fallbackResolver.query(network, dnsPayload)
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Exception) {
            null
        }
        // A valid raw answer (any RCODE) is returned normally; otherwise the
        // fallback failed -> SERVFAIL; we remain DEGRADED (we do not
        // fabricate connectivity).
        return answer
    }

    // ── Recovery probe loop ──────────────────────────────────────────────────

    private fun startProbeLoop() {
        if (probeJob != null) return
        probeJob = scope.launch {
            while (isActive) {
                if (stateAllowsProbe()) {
                    // Mark BEFORE the network round-trip so a slow probe
                    // cannot make the next tick fire again immediately; the
                    // cadence is at most one probe per interval.
                    breaker.markProbePerformed(clock.elapsedMillis())
                    runProbe()
                }
                delay(1_000L)
            }
        }
    }

    private fun stateAllowsProbe(): Boolean =
        breaker.shouldProbeNow(clock.elapsedMillis())

    private suspend fun runProbe() {
        val outcome = dohGateway.query(DnsProbePayload.build(), isProbe = true)
        breaker.onProbeOutcome(outcome)
    }

    /** Test seam: run exactly one probe immediately. */
    suspend fun probeOnce() {
        runProbe()
    }

    /** Test seam: current protection label. */
    fun currentProtection(): String = _dnsProtection.value
}
