package com.vidi.android.worker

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

    private fun openCircuit(clock: AutoRecoveryClock, breaker: DnsCircuitBreaker) {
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
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())

        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        assertEquals(DnsCircuitBreaker.Route.USE_VIDI, breaker.route())
    }
}
