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
    private val onFullStop: () -> Unit = {},
    private val onProbeLoopStarted: () -> Unit = {},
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

    private enum class LifecycleState {
        NEW,
        STARTED,
        STOPPED,
    }

    private val lifecycleLock = Any()
    private var lifecycleState = LifecycleState.NEW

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
     * Starts the service-lifetime controller. Idempotent for one service
     * instance: the first call initializes the circuit to MONITORED, starts
     * the network provider and the single probe job; subsequent starts (a
     * second normal start intent against an already-running service) must
     * NOT reset DEGRADED/RECOVERING, must NOT register the provider twice,
     * and must NOT create a duplicate probe job.
     */
    fun start() {
        synchronized(lifecycleLock) {
            when (lifecycleState) {
                LifecycleState.STARTED, LifecycleState.STOPPED -> return
                LifecycleState.NEW -> lifecycleState = LifecycleState.STARTED
            }
            resetForServiceStart()
            networkProvider.start()
            startProbeLoop()
        }
    }

    fun stop() {
        synchronized(lifecycleLock) {
            if (lifecycleState == LifecycleState.STOPPED) return
            lifecycleState = LifecycleState.STOPPED
            probeJob?.cancel()
            probeJob = null
            try {
                networkProvider.stop()
            } finally {
                // Full service stop only (never tunnel RESTART): release the
                // fallback resolver's owned executor.
                onFullStop()
            }
        }
    }

    fun onNetworkChange() {
        networkProvider.onNetworkChanged()
        breaker.onNetworkChange()
    }

    /**
     * Genuine fresh service/process start: begin believing Vidi is
     * reachable (MONITORED) and publish monitored to the exposed state flow.
     * Calling this on an already-running service instance would reset a
     * live circuit, so callers must only invoke it from the first start of
     * a real service instance.
     */
    private fun resetForServiceStart() {
        breaker.resetToMonitored()
        _dnsProtection.value = DNS_PROTECTION_MONITORED
    }

    // ── User query routing ───────────────────────────────────────────────────

    /**
     * Routes one intercepted user DNS query and returns the raw DNS payload
     * to answer with, or null for fail-closed (caller builds SERVFAIL).
     */
    suspend fun handleUserDns(dnsPayload: ByteArray): ByteArray? {
        // Single atomic routing decision per query:
        //   MONITORED  -> Vidi (fail-closed SERVFAIL on failure)
        //   DEGRADED   -> fallback (no Vidi attempt, no per-query timeout)
        //   RECOVERING -> exactly one query claims the recovery trial to
        //                 Vidi; all other concurrent queries use fallback.
        return when (breaker.route()) {
            DnsCircuitBreaker.Route.USE_VIDI -> vidiUserPath(dnsPayload)
            DnsCircuitBreaker.Route.USE_FALLBACK -> fallbackFor(dnsPayload)
            DnsCircuitBreaker.Route.CLAIM_RECOVERY_TRIAL -> recoveryTrialPath(dnsPayload)
        }
    }

    /**
     * The single RECOVERING recovery trial: this query is served by Vidi and
     * decides the transition (success -> MONITORED, eligible infra failure ->
     * DEGRADED with fallback for this query, permanent rejection -> fail
     * closed and fallback disabled).
     */
    private suspend fun recoveryTrialPath(dnsPayload: ByteArray): ByteArray? {
        val outcome = try {
            dohGateway.query(dnsPayload)
        } catch (e: kotlinx.coroutines.CancellationException) {
            // A cancelled trial is not a Vidi health result. Release the
            // claim so the next real query can try again after cancellation.
            breaker.cancelRecoveryTrial()
            throw e
        }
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

    /**
     * Normal MONITORED path. Failures feed the breaker: before the opening
     * rule is met they fail closed (SERVFAIL); the query that opens the
     * circuit is served through fallback instead.
     */
    private suspend fun vidiUserPath(dnsPayload: ByteArray): ByteArray? {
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
        onProbeLoopStarted()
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
