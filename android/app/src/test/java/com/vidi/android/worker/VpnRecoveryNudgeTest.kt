package com.vidi.android.worker

import com.vidi.android.data.api.VpnRecoveryRequest
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.delay
import org.junit.Assert.*
import org.junit.Test
import java.io.IOException

class VpnRecoveryNudgeTest {
    private val command = AuthenticatedVpnRecovery(VpnRecoveryRequest("server-command", "expiry"), "server-time", "identity")

    @Test fun highPriorityFetchesAuthorityBeforeMissingServiceController() = runBlocking {
        val calls = mutableListOf<String>()
        val coordinator = VpnRecoveryCoordinator()
        var starts = 0
        repeat(2) {
            VpnRecoveryNudge.handle(VpnRecoveryNudge.ACTION, true,
                showNotification = { calls += "notification"; true },
                fetch = { calls += "authenticated-fetch"; command },
                accept = { received ->
                    assertSame(command, received)
                    calls += "controller"
                    val result = dispatchMissingVpnServiceRecovery(coordinator,
                        VpnRecoverySnapshot(true, true, true, false), 0,
                        { starts++ }, { fail("consent UI") }, { _, _ -> fail("failure") })
                    assertEquals(if (it == 0) "service_start_requested" else "recovering", result)
                },
                fallback = { calls += "durable-checkin" },
            )
        }
        assertEquals(1, starts)
        assertEquals(List(2) { listOf("notification", "authenticated-fetch", "controller", "durable-checkin") }.flatten(), calls)
    }

    @Test fun ordinaryDowngradedOrInvisibleNudgesNeverClaimTheWindow() = runBlocking {
        for ((action, high, visible) in listOf(Triple("checkin", true, true), Triple("restart_vpn", true, true),
            Triple(VpnRecoveryNudge.ACTION, false, true), Triple(VpnRecoveryNudge.ACTION, true, false))) {
            var fallback = 0
            VpnRecoveryNudge.handle(action, high, { visible }, { fail("must defer authenticated fetch"); null },
                { fail("must not start service") }, { fallback++ })
            assertEquals(1, fallback)
        }
    }

    @Test fun absentOrFailedAuthenticatedCommandNeverRunsRecovery() = runBlocking {
        for (failure in listOf(false, true)) {
            var fallback = 0
            VpnRecoveryNudge.handle(VpnRecoveryNudge.ACTION, true, { true },
                { if (failure) throw IOException("offline"); null },
                { fail("push cannot authorize recovery") }, { fallback++ })
            assertEquals(1, fallback)
        }
    }

    @Test fun platformRestrictionIsStillClassifiedInDeliveredWindow() = runBlocking {
        var outcome = ""
        VpnRecoveryNudge.handle(VpnRecoveryNudge.ACTION, true, { true }, { command }, {
            outcome = dispatchMissingVpnServiceRecovery(VpnRecoveryCoordinator(), VpnRecoverySnapshot(true, true, true, false), 0,
                { throw IllegalStateException("restricted") }, { fail("consent UI") }, { result, _ -> assertEquals("background_start_restricted", result) })
        }, {})
        assertEquals("background_start_restricted", outcome)
    }

    @Test fun slowAuthenticationFallsBackWithoutUsingAnExpiredCallbackWindow() = runBlocking {
        var fallback = 0
        VpnRecoveryNudge.handle(VpnRecoveryNudge.ACTION, true, { true },
            { delay(VpnRecoveryNudge.CALLBACK_BUDGET_MS + 1_000); command },
            { fail("timed-out authentication must not start a service") }, { fallback++ })
        assertEquals(1, fallback)
    }
}
