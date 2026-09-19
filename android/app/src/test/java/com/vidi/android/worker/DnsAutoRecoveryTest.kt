package com.vidi.android.worker

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test
import java.util.concurrent.atomic.AtomicLong

private class AutoRecoveryClock : MonotonicClock {
    private val now = AtomicLong(0L)

    override fun elapsedMillis(): Long = now.get()

    fun advance(ms: Long) {
        now.addAndGet(ms)
    }
}

class DnsAutoRecoveryTest {
    private fun success() = DohCallOutcome.Success(byteArrayOf(1, 2, 3))

    private fun eligible() =
        DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.READ_TIMEOUT)

    private class ResettableProbeGateway(
        var nextOutcome: DohCallOutcome = DohCallOutcome.Success(byteArrayOf(1, 2, 3)),
    ) : VidiDoHGateway, VidiDoHTransportResettable {
        var resetCalls = 0
        var probeCalls = 0

        override suspend fun query(dnsPayload: ByteArray, isProbe: Boolean): DohCallOutcome {
            if (isProbe) probeCalls++
            return nextOutcome
        }

        override fun resetTransport() {
            resetCalls++
        }
    }

    private class RecoveryNetworkProvider : UnderlyingNetworkProvider {
        private val handle = object : UnderlyingNetworkHandle {
            override val displayName: String = "wlan0"
        }

        override fun start() = Unit
        override fun stop() = Unit
        override fun onNetworkChanged() = Unit
        override fun currentUnderlyingNetwork(): UnderlyingNetworkHandle? = handle
        override fun isValidUnderlying(handle: UnderlyingNetworkHandle): Boolean = true
        override fun hasValidatedPhysicalInternet(): Boolean = true
    }

    private fun openCircuit(clock: AutoRecoveryClock, breaker: DnsCircuitBreaker) {
        breaker.onUserVidiOutcome(eligible())
        clock.advance(5_000L)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(5_000L)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(5_000L)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(5_000L)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    @Test
    fun successfulBackgroundProbesAutomaticallyRestoreMonitoredDns() {
        val clock = AutoRecoveryClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)

        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        assertEquals(DnsCircuitBreaker.Route.USE_VIDI, breaker.route())
    }

    @Test
    fun fiveEligibleFailuresBeforeFifteenSecondsStayMonitored() {
        val clock = AutoRecoveryClock()
        val breaker = DnsCircuitBreaker(clock)

        repeat(5) { index ->
            breaker.onUserVidiOutcome(eligible())
            if (index < 4) clock.advance(3_000L)
        }

        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    @Test
    fun degradedDiagnosticsContainOnlyCoarseReasonAndDuration() {
        val clock = AutoRecoveryClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)

        val diagnostics = breaker.diagnostics(clock.elapsedMillis() + 1_234L)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, diagnostics.state)
        assertEquals(FailOpenEligibleReason.READ_TIMEOUT, diagnostics.lastEligibleReason)
        assertEquals(1_234L, diagnostics.degradedDurationMs)

        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.diagnostics().state)
        breaker.onProbeOutcome(success())
        assertEquals(null, breaker.diagnostics().lastEligibleReason)
        assertEquals(null, breaker.diagnostics().degradedDurationMs)
    }

    @Test
    fun transportResetWaitsForTenMinutesAndIsOneShotPerEpisode() = runBlocking {
        val clock = AutoRecoveryClock()
        val breaker = DnsCircuitBreaker(clock)
        val gateway = ResettableProbeGateway(nextOutcome = eligible())
        val controller = controller(clock, breaker, gateway)
        openCircuit(clock, breaker)

        clock.advance(DnsCircuitBreaker.LAST_RESORT_TRANSPORT_RECOVERY_MS - 1L)
        controller.probeOnce()
        assertEquals(0, gateway.resetCalls)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())

        clock.advance(1L)
        controller.probeOnce()
        assertEquals(1, gateway.resetCalls)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())

        // Repeated failed probes in the same continuous episode cannot reset
        // the transport again.
        controller.probeOnce()
        assertEquals(1, gateway.resetCalls)

        // Resetting transport is not evidence that Vidi is healthy. Only the
        // normal probe/recovery state machine can restore MONITORED.
        gateway.nextOutcome = success()
        controller.probeOnce()
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())
        gateway.nextOutcome = success()
        controller.probeOnce()
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())

        // A new degraded episode gets a new one-shot reset allowance.
        gateway.nextOutcome = eligible()
        openCircuit(clock, breaker)
        clock.advance(DnsCircuitBreaker.LAST_RESORT_TRANSPORT_RECOVERY_MS)
        controller.probeOnce()
        assertEquals(2, gateway.resetCalls)
    }

    @Test
    fun tenMinuteEpisodeIncludesRecoveringTime() = runBlocking {
        val clock = AutoRecoveryClock()
        val breaker = DnsCircuitBreaker(clock)
        val gateway = ResettableProbeGateway(nextOutcome = success())
        val controller = controller(clock, breaker, gateway)
        openCircuit(clock, breaker)

        clock.advance(5 * 60_000L)
        controller.probeOnce()
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

        clock.advance(5 * 60_000L)
        gateway.nextOutcome = eligible()
        controller.probeOnce()
        assertEquals(1, gateway.resetCalls)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    private fun controller(
        clock: AutoRecoveryClock,
        breaker: DnsCircuitBreaker,
        gateway: ResettableProbeGateway,
    ): DnsFailOpenController = DnsFailOpenController(
        dohGateway = gateway,
        fallbackResolver = RawDnsFallbackResolver { _, _ -> byteArrayOf(0x02) },
        networkProvider = RecoveryNetworkProvider(),
        breaker = breaker,
        scope = CoroutineScope(SupervisorJob() + Dispatchers.Default),
        clock = clock,
    )
}
