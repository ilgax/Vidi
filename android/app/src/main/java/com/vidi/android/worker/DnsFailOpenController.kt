package com.vidi.android.worker

import android.os.SystemClock
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * Result of an explicit forced DoH probe (teacher DNS retry or a restored
 * validated connection). The value is derived from the probe outcome itself,
 * never from the breaker's current state: [FAIL_CLOSED] disables emergency
 * fallback through existing breaker semantics, but is not DNS recovery and
 * must never be reported as one.
 */
internal enum class ForcedDnsProbeResult {
    RECOVERED,
    STILL_DEGRADED,
    FAIL_CLOSED,
}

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
    private val validatedInternetAvailable: () -> Boolean = { true },
    /**
     * Confirms the underlying network actually reaches the Internet before a
     * breaker built with requireOpenConfirmation opens. Null treats the
     * Internet as reachable.
     */
    private val internetReachable: (suspend () -> Boolean)? = null,
) {
    companion object {
        const val DNS_PROTECTION_MONITORED = "monitored"
        const val DNS_PROTECTION_DEGRADED = "degraded"
        const val HEARTBEAT_REPORT_DEBOUNCE_MS = 10_000L
    }

    internal class Logger {
        internal fun i(message: String) = System.out.println("[VidiDnsFailOpen] $message")
        internal fun w(message: String) = System.out.println("[VidiDnsFailOpen] $message")
    }

    private val _dnsProtection = MutableStateFlow(DNS_PROTECTION_MONITORED)
    val dnsProtection: StateFlow<String> = _dnsProtection.asStateFlow()
    private var probeJob: Job? = null
    private var lastProtectionReportMs = 0L
    private val transportResettable = dohGateway as? VidiDoHTransportResettable
    private val probeMutex = Mutex()

    /** Last observed validated-Internet state; null until the first refresh. */
    @Volatile
    private var lastValidatedInternet: Boolean? = null

    private enum class LifecycleState { NEW, STARTED, STOPPED }
    private val lifecycleLock = Any()
    private var lifecycleState = LifecycleState.NEW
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

    fun start() {
        synchronized(lifecycleLock) {
            when (lifecycleState) {
                LifecycleState.STARTED, LifecycleState.STOPPED -> return
                LifecycleState.NEW -> lifecycleState = LifecycleState.STARTED
            }
            breaker.resetToMonitored()
            _dnsProtection.value = DNS_PROTECTION_MONITORED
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
                onFullStop()
            }
        }
    }

    fun onNetworkChange() {
        networkProvider.onNetworkChanged()
        breaker.onNetworkChange()
    }

    suspend fun handleUserDns(
        dnsPayload: ByteArray,
        browserMetadata: BrowserAwareDnsMetadata? = null,
    ): ByteArray? = when (breaker.route()) {
        DnsCircuitBreaker.Route.USE_VIDI -> vidiUserPath(dnsPayload, browserMetadata)
        DnsCircuitBreaker.Route.USE_FALLBACK -> fallbackFor(dnsPayload)
        DnsCircuitBreaker.Route.CLAIM_RECOVERY_TRIAL ->
            recoveryTrialPath(dnsPayload, browserMetadata)
    }

    private suspend fun queryVidi(
        dnsPayload: ByteArray,
        isProbe: Boolean = false,
        browserMetadata: BrowserAwareDnsMetadata? = null,
    ): DohCallOutcome {
        val aware = dohGateway as? BrowserMetadataAwareDoHGateway
        return if (aware != null) {
            aware.query(dnsPayload, isProbe, browserMetadata)
        } else {
            dohGateway.query(dnsPayload, isProbe)
        }
    }

    private suspend fun recoveryTrialPath(
        dnsPayload: ByteArray,
        browserMetadata: BrowserAwareDnsMetadata?,
    ): ByteArray? {
        val outcome = try {
            queryVidi(dnsPayload, browserMetadata = browserMetadata)
        } catch (e: kotlinx.coroutines.CancellationException) {
            breaker.cancelRecoveryTrial()
            throw e
        }
        val state = breaker.onUserVidiOutcome(outcome)
        return when (outcome) {
            is DohCallOutcome.Success -> outcome.rawDnsResponse
            is DohCallOutcome.EligibleInfrastructure -> {
                if (state == DnsCircuitBreaker.State.DEGRADED) fallbackFor(dnsPayload) else null
            }
            is DohCallOutcome.FailClosed -> null
        }
    }

    private suspend fun vidiUserPath(
        dnsPayload: ByteArray,
        browserMetadata: BrowserAwareDnsMetadata?,
    ): ByteArray? {
        val outcome = queryVidi(dnsPayload, browserMetadata = browserMetadata)
        return when (outcome) {
            is DohCallOutcome.Success -> {
                breaker.onUserVidiOutcome(outcome)
                outcome.rawDnsResponse
            }
            is DohCallOutcome.EligibleInfrastructure -> {
                val state = breaker.onUserVidiOutcome(outcome)
                maybeConfirmOpen()
                if (state == DnsCircuitBreaker.State.DEGRADED) fallbackFor(dnsPayload) else null
            }
            is DohCallOutcome.FailClosed -> {
                breaker.onUserVidiOutcome(outcome)
                null
            }
        }
    }

    /**
     * The opening rule was met: check whether the Internet itself is
     * reachable before degrading. A network without Internet (dead Wi-Fi
     * uplink, captive portal, stale VALIDATED flag) is not a Vidi outage, so
     * the failure sequence is discarded and Android is asked to re-validate
     * the network. Runs off the query path; queries keep failing closed
     * meanwhile, exactly as before the circuit opens.
     */
    private fun maybeConfirmOpen() {
        val token = breaker.claimOpenConfirmation() ?: return
        val check = internetReachable
        if (check == null) {
            breaker.onOpenConfirmation(token, internetReachable = true)
            return
        }
        scope.launch {
            val reachable = try {
                check()
            } catch (e: kotlinx.coroutines.CancellationException) {
                throw e
            } catch (e: Exception) {
                false
            }
            if (!reachable) {
                logger.i("Vidi DoH failing but Internet unreachable; not degrading DNS protection")
                runCatching { networkProvider.reportNoInternet() }
            }
            breaker.onOpenConfirmation(token, reachable)
        }
    }

    private suspend fun fallbackFor(dnsPayload: ByteArray): ByteArray? {
        if (!localIdentityPresent()) {
            logger.w("local device identity lost while degraded; disabling emergency fallback")
            breaker.onProbeOutcome(DohCallOutcome.FailClosed(statusCode = 0))
            return null
        }
        breaker.recordFallbackQuery()
        val network = networkProvider.currentUnderlyingNetwork() ?: return null
        if (!networkProvider.isValidUnderlying(network)) {
            logger.w("refusing stale VPN/unusable network for fallback")
            return null
        }
        return try {
            fallbackResolver.query(network, dnsPayload)
        } catch (e: kotlinx.coroutines.CancellationException) {
            throw e
        } catch (e: Exception) {
            null
        }
    }

    /**
     * Re-reads validated physical Internet availability and feeds edges to
     * the circuit breaker. Losing validation resets any partial failure
     * sequence; restoring it re-arms probing immediately. It never marks Vidi
     * healthy by itself.
     */
    internal fun refreshValidatedInternet(): Boolean {
        val available = validatedInternetAvailable()
        val previous = lastValidatedInternet
        lastValidatedInternet = available
        if (previous == true && !available) {
            breaker.onValidatedInternetLost()
        } else if (previous == false && available) {
            breaker.onValidatedInternetRestored()
        }
        return available
    }

    private fun startProbeLoop() {
        if (probeJob != null) return
        onProbeLoopStarted()
        probeJob = scope.launch {
            while (isActive) {
                // A restored validated Internet connection makes the probe
                // due immediately (within this tick) instead of waiting for
                // the normal 30-second cadence.
                refreshValidatedInternet()
                if (breaker.shouldProbeNow(clock.elapsedMillis())) {
                    runProbe()
                }
                delay(1_000L)
            }
        }
    }

    private suspend fun runProbe(): DohCallOutcome = probeMutex.withLock {
        // Every probe, forced or scheduled, re-arms the cadence so a forced
        // probe can never be followed by an immediate duplicate from the loop.
        breaker.markProbePerformed(clock.elapsedMillis())
        if (breaker.claimLastResortTransportRecovery(clock.elapsedMillis())) {
            logger.w("DNS protection degraded for 10 minutes; resetting DoH transport before probe")
            runCatching { transportResettable?.resetTransport() }
                .onFailure { logger.w("DoH transport reset failed; continuing normal degraded recovery") }
        }
        val outcome = queryVidi(DnsProbePayload.build(), isProbe = true)
        breaker.onProbeOutcome(outcome)
        outcome
    }

    suspend fun probeOnce() {
        runProbe()
    }

    /**
     * Forces an actual Vidi DoH probe regardless of breaker state or the
     * 30-second cadence.
     *
     * This deliberately does NOT short-circuit when the breaker is already
     * MONITORED: an explicit retry asks "did a real DoH check succeed right
     * now?", never "is the breaker currently not DEGRADED?". The result is
     * derived from the probe outcome:
     *
     *  - Success -> RECOVERED. A successful first probe moves
     *    DEGRADED -> RECOVERING; because an explicit retry must end monitored
     *    as soon as the existing state machine allows, one confirmation probe
     *    runs immediately when recovery is still pending.
     *  - Eligible infrastructure failure -> STILL_DEGRADED.
     *  - FailClosed (non-408 4xx, missing identity) -> FAIL_CLOSED. The
     *    breaker's existing fail-closed semantics still disable emergency
     *    fallback, but this is never reported as recovery.
     */
    suspend fun forceProbeNow(): ForcedDnsProbeResult {
        var outcome = runProbe()
        if (outcome is DohCallOutcome.Success &&
            breaker.currentState() == DnsCircuitBreaker.State.RECOVERING
        ) {
            outcome = runProbe()
        }
        return when (outcome) {
            is DohCallOutcome.Success -> ForcedDnsProbeResult.RECOVERED
            is DohCallOutcome.EligibleInfrastructure -> ForcedDnsProbeResult.STILL_DEGRADED
            is DohCallOutcome.FailClosed -> ForcedDnsProbeResult.FAIL_CLOSED
        }
    }

    fun currentProtection(): String = _dnsProtection.value

    fun diagnostics(): DnsCircuitBreaker.Diagnostics = breaker.diagnostics(clock.elapsedMillis())
}
