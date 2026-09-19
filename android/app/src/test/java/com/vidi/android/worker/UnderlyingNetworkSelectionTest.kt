package com.vidi.android.worker

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import java.util.concurrent.atomic.AtomicLong

/** Deterministic monotonic clock for fallback routing tests. */
private class SelClock : MonotonicClock {
    val now = AtomicLong(0L)
    override fun elapsedMillis(): Long = now.get()
    fun advance(ms: Long) { now.addAndGet(ms) }
}

/** Fake gateway that must never be called while degraded. */
private class FailOnUseDoh : VidiDoHGateway {
    var calls = 0
    override suspend fun query(dnsPayload: ByteArray, isProbe: Boolean): DohCallOutcome {
        calls++
        return DohCallOutcome.Success(byteArrayOf(1))
    }
}

/** Fake provider with a swappable network handle. */
private class FakeProvider(
    private var handle: UnderlyingNetworkHandle?,
    var validatedInternet: Boolean = true,
) : UnderlyingNetworkProvider {
    fun setHandle(new: UnderlyingNetworkHandle?) { handle = new }
    override fun start() {}
    override fun stop() {}
    override fun onNetworkChanged() {}
    override fun currentUnderlyingNetwork(): UnderlyingNetworkHandle? = handle
    override fun isValidUnderlying(handle: UnderlyingNetworkHandle): Boolean = true
    override fun hasValidatedPhysicalInternet(): Boolean = validatedInternet
}

private class FakeHandle(override val displayName: String) : UnderlyingNetworkHandle

/**
 * Selection rules for the degraded-mode underlying network (pure predicate)
 * plus the fail-closed behavior when no usable network exists, and a guard
 * that no public resolver is ever hardcoded as the emergency fallback.
 */
class UnderlyingNetworkSelectionTest {

    // ── Pure selection rule ─────────────────────────────────────────────────

    @Test
    fun vpnNetworkIsRejected() {
        assertFalse(UnderlyingNetworkTracker.isUsableUnderlying(hasInternet = true, isVpn = true))
        assertFalse(UnderlyingNetworkTracker.isUsableUnderlying(hasInternet = false, isVpn = true))
    }

    @Test
    fun physicalNetworkIsAccepted() {
        assertTrue(UnderlyingNetworkTracker.isUsableUnderlying(hasInternet = true, isVpn = false))
    }

    @Test
    fun missingInternetIsRejected() {
        assertFalse(UnderlyingNetworkTracker.isUsableUnderlying(hasInternet = false, isVpn = false))
    }

    @Test
    fun captivePortalNetworkWithInternetBitIsAccepted() {
        // Captive portals still attach INTERNET; VALIDATED is not required so
        // portal DNS keeps working.
        assertTrue(UnderlyingNetworkTracker.isUsableUnderlying(hasInternet = true, isVpn = false))
    }

    // ── Validated physical Internet (separate DNS degradation rule) ─────────

    @Test
    fun validatedNonVpnNetworkProvesInternet() {
        assertTrue(
            UnderlyingNetworkTracker.isValidatedPhysicalInternet(
                hasInternet = true,
                isValidated = true,
                isVpn = false,
            ),
        )
    }

    @Test
    fun unvalidatedOrInternetLessNetworkNeverProvesInternet() {
        assertFalse(
            UnderlyingNetworkTracker.isValidatedPhysicalInternet(
                hasInternet = true,
                isValidated = false,
                isVpn = false,
            ),
        )
        assertFalse(
            UnderlyingNetworkTracker.isValidatedPhysicalInternet(
                hasInternet = false,
                isValidated = true,
                isVpn = false,
            ),
        )
    }

    @Test
    fun vpnIsNeverProofOfPhysicalInternet() {
        // Vidi's own VPN may report INTERNET + VALIDATED; it must never make
        // DoH failures count toward DNS degradation.
        assertFalse(
            UnderlyingNetworkTracker.isValidatedPhysicalInternet(
                hasInternet = true,
                isValidated = true,
                isVpn = true,
            ),
        )
    }

    @Test
    fun fallbackEligibilityIsUnchangedByValidationRule() {
        // Captive-portal fallback intentionally remains usable without
        // VALIDATED; only the degradation-threshold rule requires it.
        assertTrue(UnderlyingNetworkTracker.isUsableUnderlying(hasInternet = true, isVpn = false))
        assertFalse(
            UnderlyingNetworkTracker.isValidatedPhysicalInternet(
                hasInternet = true,
                isValidated = false,
                isVpn = false,
            ),
        )
    }

    // ── Fallback routing behavior through fakes ─────────────────────────────

    @Test
    fun noUnderlyingNetworkFailsClosedWithServFail() = runBlocking {
        val clock = SelClock()
        val breaker = DnsCircuitBreaker(clock)
        val doh = FailOnUseDoh()
        val controller = DnsFailOpenController(
            dohGateway = doh,
            fallbackResolver = RawDnsFallbackResolver { _, _ -> byteArrayOf(0x02) },
            networkProvider = FakeProvider(handle = null),
            breaker = breaker,
            scope = CoroutineScope(SupervisorJob() + Dispatchers.Default),
            clock = clock,
        )

        openCircuit(clock, breaker)
        val result = controller.handleUserDns(byteArrayOf(1, 2))
        assertNull("no underlying network must fail closed (SERVFAIL)", result)
        assertEquals("degraded queries must never call Vidi", 0, doh.calls)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    @Test
    fun replacementNetworkServesFallback() = runBlocking {
        val clock = SelClock()
        val breaker = DnsCircuitBreaker(clock)
        val doh = FailOnUseDoh()
        val provider = FakeProvider(FakeHandle("wlan0"))
        val controller = DnsFailOpenController(
            dohGateway = doh,
            fallbackResolver = RawDnsFallbackResolver { _, query -> query.copyOf() },
            networkProvider = provider,
            breaker = breaker,
            scope = CoroutineScope(SupervisorJob() + Dispatchers.Default),
            clock = clock,
        )
        openCircuit(clock, breaker)

        val query = byteArrayOf(9, 9, 9)
        val result = controller.handleUserDns(query)
        assertEquals("fallback answer must be returned verbatim", query.toList(), result!!.toList())

        // A different replacement network (e.g. cell tower switch) works too.
        provider.setHandle(FakeHandle("cell0"))
        val result2 = controller.handleUserDns(query)
        assertEquals(query.toList(), result2!!.toList())
    }

    @Test
    fun fallbackResolverErrorFailsClosed() = runBlocking {
        val clock = SelClock()
        val breaker = DnsCircuitBreaker(clock)
        val controller = DnsFailOpenController(
            dohGateway = FailOnUseDoh(),
            fallbackResolver = RawDnsFallbackResolver { _, _ -> null },
            networkProvider = FakeProvider(FakeHandle("wlan0")),
            breaker = breaker,
            scope = CoroutineScope(SupervisorJob() + Dispatchers.Default),
            clock = clock,
        )
        openCircuit(clock, breaker)
        assertNull(controller.handleUserDns(byteArrayOf(1)))
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }

    // ── Local identity loss while degraded ──────────────────────────────────

    @Test
    fun identityLossWhileDegradedDisablesFallbackImmediately() = runBlocking {
        val clock = SelClock()
        val breaker = DnsCircuitBreaker(clock)
        var identityPresent = true
        val doh = FailOnUseDoh()
        var fallbackCalls = 0
        val controller = DnsFailOpenController(
            dohGateway = doh,
            fallbackResolver = RawDnsFallbackResolver { _, _ ->
                fallbackCalls++
                byteArrayOf(0x02)
            },
            networkProvider = FakeProvider(FakeHandle("wlan0")),
            breaker = breaker,
            scope = CoroutineScope(SupervisorJob() + Dispatchers.Default),
            clock = clock,
            localIdentityPresent = { identityPresent },
        )
        openCircuit(clock, breaker)

        // Identity cleared (local unenrollment) while degraded: the very next
        // user query fails closed and disables emergency fallback.
        identityPresent = false
        assertNull(controller.handleUserDns(byteArrayOf(1)))
        assertEquals("fallback must not run after identity loss", 0, fallbackCalls)
        assertEquals(DnsCircuitBreaker.State.MONITORED, breaker.currentState())

        // Later queries go through the normal monitored path (Vidi, not
        // fallback) — with the gateway's own identity check this fails
        // closed; the invariant is that emergency fallback never runs again.
        controller.handleUserDns(byteArrayOf(1))
        assertEquals("fallback must never be reused after identity loss", 0, fallbackCalls)
    }

    // ── No hardcoded public resolver ────────────────────────────────────────

    @Test
    fun noHardcodedPublicResolverExistsInWorkerSources() {
        val workerDir = File("src/main/java/com/vidi/android/worker")
        val forbidden = listOf(
            "1.1.1.1", "8.8.8.8", "8.8.4.4", "9.9.9.9",
            "cloudflare-dns", "cloudflare.com", "google dns", "quad9",
        )
        val offenders = mutableListOf<String>()
        workerDir.walkTopDown().filter { it.extension == "kt" }.forEach { file ->
            file.readLines().forEachIndexed { index, line ->
                val lower = line.lowercase()
                if (forbidden.any { it in lower }) {
                    offenders += "${file.name}:${index + 1}: $line"
                }
            }
        }
        assertTrue(
            "emergency fallback must never hardcode a public resolver:\n" +
                offenders.joinToString("\n"),
            offenders.isEmpty(),
        )
    }

    // ── helper ──────────────────────────────────────────────────────────────

    private fun openCircuit(clock: SelClock, breaker: DnsCircuitBreaker) {
        val eligible = DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.READ_TIMEOUT)
        clock.advance(1_000)
        breaker.onUserVidiOutcome(eligible)
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible)
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible)
        clock.advance(500)
        breaker.onUserVidiOutcome(eligible)
        clock.advance(13_500)
        breaker.onUserVidiOutcome(eligible)
        assertEquals(DnsCircuitBreaker.State.DEGRADED, breaker.currentState())
    }
}
