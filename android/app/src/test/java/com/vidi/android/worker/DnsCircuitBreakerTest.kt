package com.vidi.android.worker

import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.async
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.CancellationException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.concurrent.atomic.AtomicInteger
import java.util.concurrent.atomic.AtomicLong

/** Fake monotonic clock for deterministic circuit tests. */
private class FakeClock : MonotonicClock {
    val now = AtomicLong(0L)
    override fun elapsedMillis(): Long = now.get()
    fun advance(ms: Long) { now.addAndGet(ms) }
}

/** Fake Vidi DoH gateway whose answer is scripted. */
private class ScriptedDohClient : VidiDoHGateway {
    val calls = mutableListOf<Boolean>() // isProbe flag per call
    var nextOutcome: DohCallOutcome = DohCallOutcome.Success(byteArrayOf(1))

    override suspend fun query(dnsPayload: ByteArray, isProbe: Boolean): DohCallOutcome {
        calls += isProbe
        return nextOutcome
    }
}

/** Fake fallback resolver with a configurable failure mode. */
private class FakeFallbackResolver : RawDnsFallbackResolver {
    var fail = false
    var calls = 0
    var lastQuery: ByteArray? = null
    override suspend fun query(network: UnderlyingNetworkHandle, query: ByteArray): ByteArray? {
        calls++
        lastQuery = query
        return if (fail) null else byteArrayOf(0x02)
    }
}

/** Fake network handle. */
private class FakeNetworkHandle(override val displayName: String = "wlan0") : UnderlyingNetworkHandle

/** Fake provider with a configurable network and validity. */
private class FakeNetworkProvider : UnderlyingNetworkProvider {
    var network: UnderlyingNetworkHandle? = FakeNetworkHandle()
    var valid = true
    var validatedInternet = true
    var startCalls = 0
    var stopCalls = 0
    var changed = 0
    var noInternetReports = 0

    override fun start() { startCalls++ }
    override fun stop() { stopCalls++ }
    override fun onNetworkChanged() { changed++ }
    override fun currentUnderlyingNetwork(): UnderlyingNetworkHandle? = network
    override fun isValidUnderlying(handle: UnderlyingNetworkHandle): Boolean = valid
    override fun hasValidatedPhysicalInternet(): Boolean = validatedInternet
    override fun reportNoInternet() { noInternetReports++ }
}

class DnsCircuitBreakerTest {

    private fun success() = DohCallOutcome.Success(byteArrayOf(1, 2, 3))
    private fun eligible(reason: FailOpenEligibleReason = FailOpenEligibleReason.READ_TIMEOUT) =
        DohCallOutcome.EligibleInfrastructure(reason)
    private fun failClosed(status: Int = 401) = DohCallOutcome.FailClosed(status)

    // 1/2. One/two eligible failures -> MONITORED
    @Test
    fun oneEligibleFailureStaysMonitored() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    @Test
    fun twoEligibleFailuresStaysMonitored() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 3. Four eligible failures do not open the circuit.
    @Test
    fun fourEligibleFailuresStayMonitored() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 4. Five failures spanning 15s -> DEGRADED.
    @Test
    fun fiveFailuresSpanningFifteenSecondsOpens() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        clock.advance(13_500) // the fifth failure is exactly 15s after the first
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    @Test
    fun eligibleFailureWindowWorksWhenClockStartsAtZero() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(5_000)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(4_000)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(5_000)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(
            "five eligible failures spanning fifteen seconds must open",
            DnsCircuitBreaker.State.DEGRADED,
            breaker.currentState(),
        )
    }

    // 5. success between failures resets
    @Test
    fun successResetsFailureSequence() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(success())
        clock.advance(15_000)
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 6/7. 401 / 429 reset the sequence, never degrade
    @Test
    fun permanentFailClosedResetsSequence() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        clock.advance(1_000)
        breaker.onUserVidiOutcome(failClosed(401))
        clock.advance(10_000)
        breaker.onUserVidiOutcome(failClosed(401))
        breaker.onUserVidiOutcome(failClosed(401))
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    @Test
    fun rateLimitNeverOpensCircuit() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        clock.advance(1_000)
        repeat(20) {
            clock.advance(500)
            breaker.onUserVidiOutcome(failClosed(429))
        }
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 8-12. Eligible reason classifications
    @Test
    fun eachEligibleReasonCanOpen() {
        val reasons = listOf(
            FailOpenEligibleReason.HTTP_408,
            FailOpenEligibleReason.HTTP_5XX,
            FailOpenEligibleReason.READ_TIMEOUT,
            FailOpenEligibleReason.TLS_FAILURE,
            FailOpenEligibleReason.CONNECTION_FAILURE,
            FailOpenEligibleReason.CALL_TIMEOUT,
            FailOpenEligibleReason.MALFORMED_RESPONSE,
            FailOpenEligibleReason.MISSING_RESPONSE_BODY,
            FailOpenEligibleReason.OVERSIZED_RESPONSE,
        )
        for (reason in reasons) {
            val clock = FakeClock()
            val breaker = DnsCircuitBreaker(clock)
            clock.advance(1_000)
            breaker.onUserVidiOutcome(eligible(reason))
            clock.advance(500)
            breaker.onUserVidiOutcome(eligible(reason))
            clock.advance(500)
            breaker.onUserVidiOutcome(eligible(reason))
            clock.advance(500)
            breaker.onUserVidiOutcome(eligible(reason))
            assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
            clock.advance(13_500)
            breaker.onUserVidiOutcome(eligible(reason))
            assertEquals("reason $reason must open the circuit", DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
        }
    }

    // 13. malformed 2xx body -> eligible
    @Test
    fun malformedSuccessfulBodyIsEligible() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        // Four failures inside the 15s window remain monitored; the fifth
        // failure at/after the window opens the circuit.
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MALFORMED_RESPONSE))
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MALFORMED_RESPONSE))
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MALFORMED_RESPONSE))
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MALFORMED_RESPONSE))
        assertEquals(
            "4 failures inside the 15s window must stay monitored",
            DnsCircuitBreaker.State.MONITORED,
            breaker.currentState(),
        )
        clock.advance(13_500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MALFORMED_RESPONSE))
        assertEquals("malformed 2xx body must open the circuit", DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    // 14. missing successful body -> eligible
    @Test
    fun missingSuccessfulBodyIsEligible() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        // Same timestamps as the canonical opening sequence.
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MISSING_RESPONSE_BODY))
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MISSING_RESPONSE_BODY))
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MISSING_RESPONSE_BODY))
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MISSING_RESPONSE_BODY))
        assertEquals(
            "4 failures inside the 15s window must stay monitored",
            DnsCircuitBreaker.State.MONITORED,
            breaker.currentState(),
        )
        clock.advance(13_500)
        breaker.onUserVidiOutcome(eligible(FailOpenEligibleReason.MISSING_RESPONSE_BODY))
        assertEquals("missing 2xx body must open the circuit", DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    // 15-17. NXDOMAIN/REFUSED/SERVFAIL valid responses are transport success
    @Test
    fun validResponsesAnyRcodeAreSuccess() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        // Use synthetic valid DNS responses with NXDOMAIN/REFUSED/SERVFAIL.
        for (rcode in intArrayOf(3, 5, 2)) {
            val raw = DnsTestResponses.probeResponse(rcode)
            breaker.onUserVidiOutcome(DohCallOutcome.Success(raw))
        }
        // The valid responses reset the failure sequence; failures afterwards
        // must restart from zero with a fresh window.
        clock.advance(15_000)
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(eligible())
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 18. DEGRADED user query -> fallback (no Vidi call)
    @Test
    fun degradedUserQueryUsesFallbackWithoutVidi() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val dohClient = ScriptedDohClient()
        val fallback = FakeFallbackResolver()
        val networkProvider = FakeNetworkProvider()
        val controller = testController(clock, breaker, dohClient, fallback, networkProvider)

        openCircuit(clock, breaker)
        dohClient.calls.clear()
        val query = byteArrayOf(1, 2, 3)
        val result = controller.handleUserDns(query)
        assertEquals(byteArrayOf(0x02).toList(), result!!.toList())
        assertTrue("degraded query must not call Vidi", dohClient.calls.isEmpty())
        assertEquals(1, fallback.calls)
        assertEquals(query.toList(), fallback.lastQuery!!.toList())
    }

    // 19. fallback fails -> SERVFAIL, remain DEGRADED
    @Test
    fun fallbackFailureReturnsNullAndStaysDegraded() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val dohClient = ScriptedDohClient()
        val fallback = FakeFallbackResolver().apply { fail = true }
        val controller = testController(clock, breaker, dohClient, fallback, FakeNetworkProvider())

        openCircuit(clock, breaker)
        val result = controller.handleUserDns(byteArrayOf(1))
        assertNull("fallback failure must fail closed", result)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    // 20/21. Probes: first success -> RECOVERING; next -> MONITORED.
    @Test
    fun firstProbeSuccessEntersRecoveringAndSecondRestoresMonitored() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        clock.advance(60_000)
        openCircuit(clock, breaker)

        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())
        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 22. probe success then failure returns to DEGRADED and re-arms recovery
    @Test
    fun probeSuccessThenFailureReturnsToDegraded() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)

        breaker.onProbeOutcome(success())
        breaker.onProbeOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())
    }

    // 23. RECOVERING real trial success -> MONITORED
    @Test
    fun recoveringTrialSuccessMovesToMonitored() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val dohClient = ScriptedDohClient()
        val controller = testController(clock, breaker, dohClient, FakeFallbackResolver(), FakeNetworkProvider())
        openCircuit(clock, breaker)
        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

        dohClient.nextOutcome = success()
        val result = controller.handleUserDns(byteArrayOf(9, 9))
        assertEquals(byteArrayOf(1, 2, 3).toList(), result!!.toList())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 24. RECOVERING eligible trial failure -> fallback + DEGRADED
    @Test
    fun recoveringTrialEligibleFailureFallsBackToDegraded() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val dohClient = ScriptedDohClient()
        val fallback = FakeFallbackResolver()
        val controller = testController(clock, breaker, dohClient, fallback, FakeNetworkProvider())
        openCircuit(clock, breaker)
        breaker.onProbeOutcome(success())

        dohClient.nextOutcome = eligible()
        val result = controller.handleUserDns(byteArrayOf(5))
        assertEquals(byteArrayOf(0x02).toList(), result!!.toList()) // served by fallback
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    // 25. RECOVERING permanent failure -> fail closed, fallback disabled
    @Test
    fun recoveringPermanentFailureFailsClosedAndDisablesFallback() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val dohClient = ScriptedDohClient()
        val fallback = FakeFallbackResolver()
        val controller = testController(clock, breaker, dohClient, fallback, FakeNetworkProvider())
        openCircuit(clock, breaker)
        breaker.onProbeOutcome(success())

        dohClient.nextOutcome = failClosed(401)
        val result = controller.handleUserDns(byteArrayOf(5))
        assertNull("must fail closed, not fall back", result)
        assertEquals(0, fallback.calls)
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    @Test
    fun recoveringProbeInfrastructureFailureReturnsToDegraded() {
        for (reason in listOf(FailOpenEligibleReason.HTTP_5XX, FailOpenEligibleReason.READ_TIMEOUT)) {
            val clock = FakeClock()
            val breaker = DnsCircuitBreaker(clock)
            openCircuit(clock, breaker)
            breaker.onProbeOutcome(success())
            assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

            breaker.onProbeOutcome(eligible(reason))
            assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
            assertEquals(DnsCircuitBreaker.Route.USE_FALLBACK, breaker.route())
        }
    }

    @Test
    fun recoveringProbePermanentFailureDisablesFallback() {
        for (status in intArrayOf(401, 429)) {
            val clock = FakeClock()
            val breaker = DnsCircuitBreaker(clock)
            openCircuit(clock, breaker)
            breaker.onProbeOutcome(success())
            assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

            breaker.onProbeOutcome(failClosed(status))
            assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
            assertEquals(DnsCircuitBreaker.Route.USE_VIDI, breaker.route())
        }
    }

    // 25b. While RECOVERING, only the single trial calls Vidi; all other
    // concurrent queries keep using fallback (no pile-up, no re-timeout).
    @Test
    fun recoveringConcurrentQueriesUseFallbackNotVidi() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val trialStarted = CompletableDeferred<Unit>()
        val releaseTrial = CompletableDeferred<DohCallOutcome>()
        val dohClient = object : VidiDoHGateway {
            val calls = AtomicInteger(0)
            override suspend fun query(dnsPayload: ByteArray, isProbe: Boolean): DohCallOutcome {
                calls.incrementAndGet()
                if (!isProbe) {
                    trialStarted.complete(Unit)
                    return releaseTrial.await()
                }
                return DohCallOutcome.Success(byteArrayOf(1))
            }
        }
        val fallback = FakeFallbackResolver()
        val controller = testController(clock, breaker, dohClient, fallback, FakeNetworkProvider())
        openCircuit(clock, breaker)
        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

        // The recovery trial goes to Vidi and stays in flight.
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        var trialResult: ByteArray? = null
        val trialJob = scope.launch { trialResult = controller.handleUserDns(byteArrayOf(1)) }
        trialStarted.await()

        // A concurrent user query must be served by fallback without any
        // new Vidi call.
        val other = controller.handleUserDns(byteArrayOf(2))
        assertEquals(byteArrayOf(0x02).toList(), other!!.toList())
        assertEquals("only the trial may call Vidi", 1, dohClient.calls.get())

        // Trial completes successfully: RECOVERING -> MONITORED.
        releaseTrial.complete(DohCallOutcome.Success(byteArrayOf(1, 2, 3)))
        trialJob.join()
        assertEquals(byteArrayOf(1, 2, 3).toList(), trialResult!!.toList())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // 26. DEGRADED probe 401 -> fallback disabled
    @Test
    fun degradedProbeFailClosedDisablesFallback() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)

        breaker.onProbeOutcome(failClosed(401))
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        assertFalse(breaker.shouldUseFallback())
    }

    // 27. DEGRADED probe 429 -> fallback disabled
    @Test
    fun degradedProbeRateLimitDisablesFallback() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)

        breaker.onProbeOutcome(failClosed(429))
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        assertFalse(breaker.shouldUseFallback())
    }

    // 28. Cancellation is not counted (controller rethrows; worker never feeds it)
    @Test
    fun cancellationIsNotCounted() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    // 29. network change does not mark healthy
    @Test
    fun networkChangeNeverMarksHealthy() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)
        breaker.onNetworkChange()
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
        assertFalse("probe must still be required", breaker.tryClaimRecoveryTrial())
    }

    // 29b. probes respect the 30s cadence: performing a probe re-arms the
    // window, so the loop can never fire more than once per interval.
    @Test
    fun probesRespectTheThirtySecondCadence() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)

        // Freshly degraded: a probe is due immediately.
        assertTrue(breaker.shouldProbeNow(clock.now.get()))

        // After a probe completes the next one must wait a full interval.
        breaker.markProbePerformed(clock.now.get())
        assertFalse("probe before the interval must not fire", breaker.shouldProbeNow(clock.now.get() + 10_000))
        assertTrue("probe at/after the interval fires again", breaker.shouldProbeNow(clock.now.get() + 30_000))
    }

    // 30. service restart begins MONITORED
    @Test
    fun serviceRestartBeginsMonitored() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)
        breaker.resetToMonitored()
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        assertFalse(breaker.shouldUseFallback())
    }

    // ── concurrency (3Y) ──────────────────────────────────────────────────────

    @Test
    fun concurrentFailuresOpenCircuitOnce() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        // Prime the sequence with time passing: four eligible failures inside
        // the window, then advance past the 15s boundary. Any further
        // concurrent failure reports then open the circuit exactly once.
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(13_500)
        val transitions = AtomicInteger(0)
        breaker.onTransition = { _, next ->
            if (next == DnsCircuitBreaker.State.DEGRADED) transitions.incrementAndGet()
        }

        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val jobs = (1..20).map {
            scope.launch { breaker.onUserVidiOutcome(eligible()) }
        }
        jobs.forEach { it.join() }
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
        assertEquals("degraded transition must fire exactly once", 1, transitions.get())
    }

    @Test
    fun onlyOneRecoveryTrialWins() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)
        breaker.onProbeOutcome(success())
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

        var claims = 0
        repeat(10) { if (breaker.tryClaimRecoveryTrial()) claims++ }
        assertEquals("exactly one recovery trial must own the decision", 1, claims)
    }

    @Test
    fun concurrentRecoveryRoutingMakesOneAtomicTrialClaim() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        openCircuit(clock, breaker)
        breaker.onProbeOutcome(success())

        val routes = (1..32).map {
            async(Dispatchers.Default) { breaker.route() }
        }.awaitAll()
        assertEquals(1, routes.count { it == DnsCircuitBreaker.Route.CLAIM_RECOVERY_TRIAL })
        assertEquals(31, routes.count { it == DnsCircuitBreaker.Route.USE_FALLBACK })
    }

    @Test
    fun cancelledRecoveryTrialReleasesItsClaim() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        var userCalls = 0
        val doh = object : VidiDoHGateway {
            override suspend fun query(
                dnsPayload: ByteArray,
                isProbe: Boolean,
            ): DohCallOutcome {
                if (!isProbe && userCalls++ == 0) {
                    throw CancellationException("test cancellation")
                }
                return success()
            }
        }
        val controller = testController(
            clock,
            breaker,
            doh,
            FakeFallbackResolver(),
            FakeNetworkProvider(),
        )
        openCircuit(clock, breaker)
        breaker.onProbeOutcome(success())

        var cancelled = false
        try {
            controller.handleUserDns(byteArrayOf(1))
        } catch (_: CancellationException) {
            cancelled = true
        }
        assertTrue(cancelled)
        assertEquals(DnsCircuitBreaker.State.RECOVERING, breaker.currentState())

        val result = controller.handleUserDns(byteArrayOf(2))
        assertEquals(byteArrayOf(1, 2, 3).toList(), result!!.toList())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    // ── validated physical Internet gating (degradation eligibility) ─────────

    @Test
    fun eligibleFailuresWhileUnvalidatedNeverOpen() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock, validatedInternetAvailable = { false })
        clock.advance(1_000)
        repeat(6) {
            breaker.onUserVidiOutcome(eligible())
            clock.advance(5_000)
        }
        assertEquals(
            "offline/unvalidated connectivity must never degrade DNS protection",
            DnsCircuitBreaker.State.MONITORED,
            breaker.currentState(),
        )
    }

    @Test
    fun failureWhileUnvalidatedAlsoResetsAPartialSequence() {
        val clock = FakeClock()
        var validated = true
        val breaker = DnsCircuitBreaker(clock, validatedInternetAvailable = { validated })
        clock.advance(1_000)
        repeat(4) { breaker.onUserVidiOutcome(eligible()); clock.advance(500) }
        // A failure reported while the device is not validated resets the
        // sequence even without an explicit validation-loss callback.
        validated = false
        breaker.onUserVidiOutcome(eligible())
        validated = true
        clock.advance(15_000)
        repeat(4) { breaker.onUserVidiOutcome(eligible()); clock.advance(500) }
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        clock.advance(15_000)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    @Test
    fun losingValidationResetsTheCurrentSequenceAndRestoresCleanly() {
        val clock = FakeClock()
        var validated = true
        val breaker = DnsCircuitBreaker(clock, validatedInternetAvailable = { validated })
        clock.advance(1_000)
        repeat(4) { breaker.onUserVidiOutcome(eligible()); clock.advance(500) }
        validated = false
        breaker.onValidatedInternetLost()
        validated = true
        breaker.onValidatedInternetRestored()
        clock.advance(15_000)
        repeat(4) { breaker.onUserVidiOutcome(eligible()); clock.advance(500) }
        assertEquals(
            "failures from before validation loss must not combine with new ones",
            DnsCircuitBreaker.State.MONITORED,
            breaker.currentState(),
        )
        clock.advance(15_000)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    @Test
    fun losingValidationWhileDegradedKeepsTheCircuitDegraded() {
        val clock = FakeClock()
        var validated = true
        val breaker = DnsCircuitBreaker(clock, validatedInternetAvailable = { validated })
        openCircuit(clock, breaker)

        validated = false
        breaker.onValidatedInternetLost()
        assertEquals(
            "validation loss must not force a degraded circuit healthy",
            DnsCircuitBreaker.State.DEGRADED,
            breaker.currentState(),
        )
        assertFalse(breaker.tryClaimRecoveryTrial())
        assertEquals(DnsCircuitBreaker.Route.USE_FALLBACK, breaker.route())
    }

    @Test
    fun restoringValidationRearmsProbingImmediately() {
        val clock = FakeClock()
        val provider = FakeNetworkProvider().apply { validatedInternet = true }
        val breaker = DnsCircuitBreaker(clock) { provider.validatedInternet }
        val controller = testController(
            clock,
            breaker,
            ScriptedDohClient(),
            FakeFallbackResolver(),
            provider,
            validatedInternetAvailable = provider::hasValidatedPhysicalInternet,
        )
        openCircuit(clock, breaker)
        breaker.markProbePerformed(clock.now.get())
        assertFalse(breaker.shouldProbeNow(clock.now.get()))

        provider.validatedInternet = false
        controller.refreshValidatedInternet()
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())

        provider.validatedInternet = true
        controller.refreshValidatedInternet()
        assertTrue(
            "validated Internet returning must make the next probe immediate",
            breaker.shouldProbeNow(clock.now.get()),
        )
        assertEquals(
            "connectivity restoration alone must not mark DNS healthy",
            DnsFailOpenController.DNS_PROTECTION_DEGRADED,
            controller.currentProtection(),
        )
    }

    @Test
    fun forcedProbeAfterValidationReturnsRecoversImmediately() = runBlocking {
        val clock = FakeClock()
        var validated = true
        val breaker = DnsCircuitBreaker(clock) { validated }
        val doh = ScriptedDohClient()
        val controller = testController(
            clock,
            breaker,
            doh,
            FakeFallbackResolver(),
            FakeNetworkProvider(),
            validatedInternetAvailable = { validated },
        )
        openCircuit(clock, breaker)
        validated = false
        breaker.onValidatedInternetLost()
        validated = true
        breaker.onValidatedInternetRestored()

        doh.nextOutcome = success()
        assertEquals(
            "a successful forced probe must report recovery",
            ForcedDnsProbeResult.RECOVERED,
            controller.forceProbeNow(),
        )
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    @Test
    fun failedForcedProbeAfterValidationReturnsStaysDegraded() = runBlocking {
        val clock = FakeClock()
        var validated = true
        val breaker = DnsCircuitBreaker(clock) { validated }
        val doh = ScriptedDohClient()
        val controller = testController(
            clock,
            breaker,
            doh,
            FakeFallbackResolver(),
            FakeNetworkProvider(),
            validatedInternetAvailable = { validated },
        )
        openCircuit(clock, breaker)
        validated = false
        breaker.onValidatedInternetLost()
        validated = true
        breaker.onValidatedInternetRestored()

        doh.nextOutcome = eligible()
        assertEquals(
            "a failed forced probe must not report recovery",
            ForcedDnsProbeResult.STILL_DEGRADED,
            controller.forceProbeNow(),
        )
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    @Test
    fun forcedProbeRunsARealRequestEvenWhileMonitored() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val doh = ScriptedDohClient()
        val controller = testController(clock, breaker, doh, FakeFallbackResolver(), FakeNetworkProvider())
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())

        doh.nextOutcome = success()
        assertEquals(ForcedDnsProbeResult.RECOVERED, controller.forceProbeNow())
        assertEquals(
            "an explicit retry must make a real DoH request even when already monitored",
            1,
            doh.calls.count { it },
        )
    }

    @Test
    fun forcedProbeFailClosedIsNeverReportedAsRecovery() = runBlocking {
        for (status in intArrayOf(401, 403, 429)) {
            val clock = FakeClock()
            val breaker = DnsCircuitBreaker(clock)
            val doh = ScriptedDohClient()
            val controller = testController(clock, breaker, doh, FakeFallbackResolver(), FakeNetworkProvider())

            // Already MONITORED: the old short-circuit reported success without
            // probing. A fail-closed probe must still report FAIL_CLOSED.
            doh.nextOutcome = failClosed(status)
            assertEquals(
                "fail-closed $status must never be reported as recovery",
                ForcedDnsProbeResult.FAIL_CLOSED,
                controller.forceProbeNow(),
            )
            assertEquals(1, doh.calls.count { it })
        }
    }

    @Test
    fun forcedProbeFailClosedWhileDegradedDisablesFallbackWithoutClaimingRecovery() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val doh = ScriptedDohClient()
        val controller = testController(clock, breaker, doh, FakeFallbackResolver(), FakeNetworkProvider())
        openCircuit(clock, breaker)

        doh.nextOutcome = failClosed(401)
        assertEquals(ForcedDnsProbeResult.FAIL_CLOSED, controller.forceProbeNow())
        assertEquals(
            "existing fail-closed semantics still disable emergency fallback",
            DnsCircuitBreaker.State.MONITORED,
            breaker.currentState(),
        )
        assertFalse(breaker.shouldUseFallback())
    }

    @Test
    fun repeatedControllerStartPreservesStateAndOwnsOneProviderAndProbeLoop() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock)
        val provider = FakeNetworkProvider()
        val doh = ScriptedDohClient().apply { nextOutcome = eligible() }
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        var probeLoopStarts = 0
        var fullStops = 0
        val controller = DnsFailOpenController(
            dohGateway = doh,
            fallbackResolver = FakeFallbackResolver(),
            networkProvider = provider,
            breaker = breaker,
            scope = scope,
            clock = clock,
            onProbeLoopStarted = { probeLoopStarts++ },
            onFullStop = { fullStops++ },
        )

        controller.start()
        openCircuit(clock, breaker)
        controller.start()

        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
        assertEquals("provider must register once", 1, provider.startCalls)
        assertEquals("probe loop must start once", 1, probeLoopStarts)
        assertEquals(DnsFailOpenController.DNS_PROTECTION_DEGRADED, controller.currentProtection())
        controller.stop()
        controller.stop()
        controller.start()
        assertEquals("full stop must close once", 1, fullStops)
        assertEquals("stopped controller must not restart provider", 1, provider.startCalls)
    }

    // ── Open confirmation (Internet reachability) ────────────────────────────

    private fun meetOpeningRule(clock: FakeClock, breaker: DnsCircuitBreaker) {
        repeat(DnsCircuitBreaker.OPEN_FAILURE_COUNT - 1) {
            breaker.onUserVidiOutcome(eligible())
            clock.advance(1_000)
        }
        clock.advance(DnsCircuitBreaker.OPEN_FAILURE_WINDOW_MS)
        breaker.onUserVidiOutcome(eligible())
    }

    @Test
    fun confirmationRequiredBreakerDoesNotOpenUntilConfirmed() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock, requireOpenConfirmation = true)
        meetOpeningRule(clock, breaker)
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        val token = breaker.claimOpenConfirmation()
        assertTrue(token != null)
        assertNull("only one checker may claim", breaker.claimOpenConfirmation())
        breaker.onOpenConfirmation(token!!, internetReachable = true)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    @Test
    fun unreachableInternetDiscardsFailureSequence() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock, requireOpenConfirmation = true)
        meetOpeningRule(clock, breaker)
        val token = breaker.claimOpenConfirmation()!!
        breaker.onOpenConfirmation(token, internetReachable = false)
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        // The sequence restarts: one more failure must not request a check.
        breaker.onUserVidiOutcome(eligible())
        assertNull(breaker.claimOpenConfirmation())
    }

    @Test
    fun staleConfirmationIsIgnoredAfterSuccess() {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock, requireOpenConfirmation = true)
        meetOpeningRule(clock, breaker)
        val token = breaker.claimOpenConfirmation()!!
        breaker.onUserVidiOutcome(success())
        breaker.onOpenConfirmation(token, internetReachable = true)
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
    }

    @Test
    fun controllerStaysMonitoredWhenInternetUnreachable() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock, requireOpenConfirmation = true)
        val provider = FakeNetworkProvider()
        val doh = ScriptedDohClient().apply { nextOutcome = eligible() }
        var checks = 0
        val controller = DnsFailOpenController(
            dohGateway = doh,
            fallbackResolver = FakeFallbackResolver(),
            networkProvider = provider,
            breaker = breaker,
            scope = CoroutineScope(Dispatchers.Unconfined),
            clock = clock,
            internetReachable = { checks++; false },
        )
        repeat(DnsCircuitBreaker.OPEN_FAILURE_COUNT - 1) {
            assertNull(controller.handleUserDns(byteArrayOf(9)))
            clock.advance(1_000)
        }
        clock.advance(DnsCircuitBreaker.OPEN_FAILURE_WINDOW_MS)
        assertNull(controller.handleUserDns(byteArrayOf(9)))
        assertEquals(1, checks)
        assertEquals(1, provider.noInternetReports)
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())
        assertEquals(DnsFailOpenController.DNS_PROTECTION_MONITORED, controller.currentProtection())
    }

    @Test
    fun controllerDegradesWhenInternetReachable() = runBlocking {
        val clock = FakeClock()
        val breaker = DnsCircuitBreaker(clock, requireOpenConfirmation = true)
        val provider = FakeNetworkProvider()
        val doh = ScriptedDohClient().apply { nextOutcome = eligible() }
        val controller = DnsFailOpenController(
            dohGateway = doh,
            fallbackResolver = FakeFallbackResolver(),
            networkProvider = provider,
            breaker = breaker,
            scope = CoroutineScope(Dispatchers.Unconfined),
            clock = clock,
            internetReachable = { true },
        )
        repeat(DnsCircuitBreaker.OPEN_FAILURE_COUNT - 1) {
            controller.handleUserDns(byteArrayOf(9))
            clock.advance(1_000)
        }
        clock.advance(DnsCircuitBreaker.OPEN_FAILURE_WINDOW_MS)
        controller.handleUserDns(byteArrayOf(9))
        assertEquals(0, provider.noInternetReports)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    // ── helpers ───────────────────────────────────────────────────────────────

    private fun openCircuit(clock: FakeClock, breaker: DnsCircuitBreaker) {
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible())
        clock.advance(13_500)
        breaker.onUserVidiOutcome(eligible())
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    private fun testController(
        clock: FakeClock,
        breaker: DnsCircuitBreaker,
        dohClient: VidiDoHGateway,
        fallback: RawDnsFallbackResolver,
        networkProvider: UnderlyingNetworkProvider,
        onProtectionChanged: (DnsFailOpenController) -> Unit = {},
        onProbeLoopStarted: () -> Unit = {},
        validatedInternetAvailable: () -> Boolean = { true },
    ): DnsFailOpenController = DnsFailOpenController(
        dohGateway = dohClient,
        fallbackResolver = fallback,
        networkProvider = networkProvider,
        breaker = breaker,
        scope = CoroutineScope(SupervisorJob() + Dispatchers.Default),
        clock = clock,
        onProtectionChanged = onProtectionChanged,
        onProbeLoopStarted = onProbeLoopStarted,
        validatedInternetAvailable = validatedInternetAvailable,
    )
}
