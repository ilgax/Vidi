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

    internal class Logger {
        internal fun i(message: String) = System.out.println("[VidiDnsFailOpen] $message")
        internal fun w(message: String) = System.out.println("[VidiDnsFailOpen] $message")
    }

    private val _dnsProtection = MutableStateFlow(DNS_PROTECTION_MONITORED)
    val dnsProtection: StateFlow<String> = _dnsProtection.asStateFlow()
    private var probeJob: Job? = null
    private var lastProtectionReportMs = 0L
    private val transportResettable = dohGateway as? VidiDoHTransportResettable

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
                if (state == DnsCircuitBreaker.State.DEGRADED) fallbackFor(dnsPayload) else null
            }
            is DohCallOutcome.FailClosed -> {
                breaker.onUserVidiOutcome(outcome)
                null
            }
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

    private fun startProbeLoop() {
        if (probeJob != null) return
        onProbeLoopStarted()
        probeJob = scope.launch {
            while (isActive) {
                if (breaker.shouldProbeNow(clock.elapsedMillis())) {
                    breaker.markProbePerformed(clock.elapsedMillis())
                    runProbe()
                }
                delay(1_000L)
            }
        }
    }

    private suspend fun runProbe() {
        if (breaker.claimLastResortTransportRecovery(clock.elapsedMillis())) {
            logger.w("DNS protection degraded for 10 minutes; resetting DoH transport before probe")
            runCatching { transportResettable?.resetTransport() }
                .onFailure { logger.w("DoH transport reset failed; continuing normal degraded recovery") }
        }
        val outcome = queryVidi(DnsProbePayload.build(), isProbe = true)
        breaker.onProbeOutcome(outcome)
    }

    suspend fun probeOnce() {
        runProbe()
    }

    fun currentProtection(): String = _dnsProtection.value

    fun diagnostics(): DnsCircuitBreaker.Diagnostics = breaker.diagnostics(clock.elapsedMillis())
}
