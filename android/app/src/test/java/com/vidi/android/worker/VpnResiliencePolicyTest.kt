package com.vidi.android.worker

import com.vidi.android.data.api.VpnRecoveryRequest
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant
import java.util.UUID

class VpnResiliencePolicyTest {
    @Test fun alwaysOnObservationsKeepUnknownDistinctFromDisabled() {
        assertEquals("enabled", VpnResiliencePolicy.alwaysOnState(true, true, true, 100L, 200))
        assertEquals("disabled", VpnResiliencePolicy.alwaysOnState(true, true, false, 100L, 200))
        assertEquals("not_currently_verified", VpnResiliencePolicy.alwaysOnState(true, false, false, 100L, 200))
        assertEquals("not_currently_verified", VpnResiliencePolicy.alwaysOnState(true, true, false, 100L, 400_000))
        assertEquals("not_currently_verified", VpnResiliencePolicy.alwaysOnState(true, true, null, null, 200))
        assertEquals("unsupported", VpnResiliencePolicy.alwaysOnState(false, false, false, 100L, 200))
    }

    @Test fun observationAndInterruptionStateSurviveSerialization() {
        val state = VpnRecoveryHealth(always_on_last_verified = false, lockdown_last_verified = true, verified_at_ms = 100)
            .interrupted(200, "service_lost")
        val restored = Json.decodeFromString<VpnRecoveryHealth>(Json.encodeToString(state))
        assertEquals(state, restored)
        assertEquals(false, restored.always_on_last_verified)
        assertEquals(true, restored.lockdown_last_verified)
    }

    @Test fun briefReconnectsDoNotClearRepeatedEpisodeAndStabilityDoes() {
        var state = VpnRecoveryHealth()
        repeat(3) { index ->
            state = state.interrupted(index * 10_000L, "revoked_or_replaced").established(index * 10_000L + 3_000)
        }
        assertTrue(state.repeated_interruptions)
        assertEquals(3, state.interruptions.size)
        assertEquals(3_000L, state.interruptions.last().duration_ms)
        assertTrue(state.observedHealthy(24_000).repeated_interruptions)
        val stable = state.observedHealthy(23_000 + VpnResiliencePolicy.STABLE_INTERVAL_MS)
        assertFalse(stable.repeated_interruptions)
        assertTrue(stable.interruptions.isEmpty())
    }

    @Test fun isolatedAndDuplicateOutageObservationsDoNotInflateHistory() {
        val state = VpnRecoveryHealth().interrupted(1, "service_lost").interrupted(2, "service_lost")
        assertEquals(1, state.interruptions.size)
        assertFalse(state.repeated_interruptions)
        assertFalse(state.possible_vpn_conflict)
        val later = state.established(3).interrupted(VpnResiliencePolicy.INTERRUPTION_WINDOW_MS + 4, "unexpected_tunnel_end")
        assertFalse(later.repeated_interruptions)
    }

    @Test fun initialSetupAndAuthorizedStopAreNotServiceLosses() {
        assertTrue(VpnRecoveryHealth().serviceLost(100).interruptions.isEmpty())
        val running = VpnRecoveryHealth().established(100)
        assertEquals("service_lost", running.serviceLost(200).interruptions.single().reason)
        assertTrue(running.copy(tunnel_active = false, healthy_since_ms = null).serviceLost(200).interruptions.isEmpty())
    }

    @Test fun rapidLossesKeepBoundedRecoveryAndRevokeAloneIsNotConflictEvidence() {
        assertFalse(VpnResiliencePolicy.canObserveConflict(false, 0, 2_000))
        assertFalse(VpnResiliencePolicy.canObserveConflict(true, 0, 6_000))
        assertFalse(VpnResiliencePolicy.canObserveConflict(false, null, 6_000))
        assertTrue(VpnResiliencePolicy.canObserveConflict(false, 0, 5_000))
        var state = VpnRecoveryHealth()
        repeat(3) { state = state.interrupted(it * 10_000L, "revoked_or_replaced"); if (it < 2) state = state.established(it * 10_000L + 3_000) }
        assertEquals(22_000L, state.retry_at_ms)
        assertFalse(state.possible_vpn_conflict)
        assertTrue(state.interrupted(21_000, "unknown", possibleConflict = true).possible_vpn_conflict)
        val delays = listOf(2_000L, 5_000L, 15_000L, 30_000L, 60_000L, 60_000L)
        for ((index, delay) in delays.withIndex()) {
            assertEquals(delay, VpnResiliencePolicy.interruptionRetryDelay(index + 3))
        }
        repeat(15) { index ->
            val lossAt = 30_000L + index * 10_000
            state = state.established(lossAt - 1).interrupted(lossAt, "revoked_or_replaced", possibleConflict = true)
            assertTrue(state.repeated_interruptions)
            assertTrue(state.retry_at_ms - lossAt in 2_000L..60_000L)
        }
    }

    @Test fun historyAndInterruptionStorageAreBounded() {
        var state = VpnRecoveryHealth()
        repeat(500) {
            state = state.interrupted(it * 1000L, "unknown").established(it * 1000L + 1)
                .append(VpnRecoveryEvent(it.toLong(), "establishment", true, true, true, "granted", null, "recovered"))
        }
        assertEquals(32, state.history.size)
        assertEquals(32, state.interruptions.size)
        assertEquals(499L, state.history.last().at_ms)
    }

    @Test fun missingServiceUsesSameLeaseAndNeverDuplicatesStarts() {
        val coordinator = VpnRecoveryCoordinator()
        var starts = 0
        val snapshot = VpnRecoverySnapshot(true, true, true, false)
        fun dispatch() = dispatchMissingVpnServiceRecovery(coordinator, snapshot, 0, { starts++ }, { fail("repair") }, { _, _ -> fail("failed") })
        assertEquals("service_start_requested", dispatch())
        assertEquals("recovering", dispatch())
        assertEquals(1, starts)
        coordinator.recordSuccessfulEstablishment()
        assertEquals("service_start_requested", dispatch())
        assertEquals(2, starts)
    }

    @Test fun restrictedMissingServiceStartIsClassifiedAndRateLimited() {
        val coordinator = VpnRecoveryCoordinator()
        var failure: String? = null
        val snapshot = VpnRecoverySnapshot(true, true, true, false)
        val result = dispatchMissingVpnServiceRecovery(coordinator, snapshot, 0,
            { throw IllegalStateException("background") }, { fail("repair") }, { outcome, delay -> failure = outcome; assertEquals(2000L, delay) })
        assertEquals("background_start_restricted", result)
        assertEquals(result, failure)
        assertEquals(VpnRecoveryAction.NONE, coordinator.requestWatchdogRecovery(snapshot, 1_000))
    }

    @Test fun consentOnlyShowsRepairAndStopUnenrollmentAndActiveStatesNeverStart() {
        for ((snapshot, expected) in listOf(
            VpnRecoverySnapshot(false, true, true, false) to "unenrolled",
            VpnRecoverySnapshot(true, false, true, false) to "monitoring_not_expected",
            VpnRecoverySnapshot(true, true, true, true) to "already_running",
            VpnRecoverySnapshot(true, true, false, false) to "consent_required",
        )) {
            var repairs = 0
            assertEquals(expected, dispatchMissingVpnServiceRecovery(VpnRecoveryCoordinator(), snapshot, 0,
                { fail("must not start service or consent UI") }, { repairs++ }, { _, _ -> fail("failure") }))
            assertEquals(if (expected == "consent_required") 1 else 0, repairs)
        }
    }

    @Test fun authoritativeRequestExpiryAndResultsAreConservative() {
        val now = Instant.parse("2026-09-09T10:00:00Z")
        val request = VpnRecoveryRequest(UUID.randomUUID().toString(), now.plusSeconds(300).toString())
        assertTrue(VpnRecoveryCommandPolicy.valid(request, now.toString()))
        assertFalse(VpnRecoveryCommandPolicy.valid(request, request.expires_at))
        assertFalse(VpnRecoveryCommandPolicy.valid(request, null))
        assertFalse(VpnRecoveryCommandPolicy.valid(request.copy(id = "invalid"), now.toString()))
        assertEquals("already_running", VpnRecoveryCommandPolicy.result("already_running", true))
        assertEquals("succeeded", VpnRecoveryCommandPolicy.result("tunnel_recovery_requested", true))
        assertEquals("recovering", VpnRecoveryCommandPolicy.result("service_start_requested", false))
        assertEquals("consent_required", VpnRecoveryCommandPolicy.result("consent_required", false))
    }

    @Test fun completedAndInProgressCommandsAreIdempotentAcrossPersistence() {
        val request = VpnRecoveryRequest(UUID.randomUUID().toString(), "2026-09-09T10:05:00Z")
        val stored = StoredVpnRequest(request, "identity-fingerprint", "recovering")
        val restored = Json.decodeFromString<StoredVpnRequest>(Json.encodeToString(stored))
        assertFalse(VpnRecoveryCommandPolicy.shouldAccept(request.id, restored, stored.deviceKey, emptyList()))
        assertFalse(VpnRecoveryCommandPolicy.shouldAccept(request.id, null, stored.deviceKey, listOf(request.id)))
        assertTrue(VpnRecoveryCommandPolicy.shouldAccept(request.id, stored.copy(status = "received"), stored.deviceKey, emptyList()))
    }

    @Test fun foregroundRestrictionsWaitForSupportedOpportunities() {
        assertTrue(VpnResiliencePolicy.permittedOpportunity("app_foreground"))
        assertTrue(VpnResiliencePolicy.permittedOpportunity("boot_unlock_or_update"))
        assertFalse(VpnResiliencePolicy.permittedOpportunity("heartbeat"))
        assertFalse(VpnResiliencePolicy.permittedOpportunity("durable_wake"))
        assertFalse(VpnResiliencePolicy.permittedOpportunity("teacher_request"))
        assertTrue(VpnResiliencePolicy.permittedOpportunity("teacher_fcm_window"))
    }

    @Test fun inFlightCommandReportsAsynchronousActionRequired() {
        assertEquals("consent_required", VpnRecoveryCommandPolicy.reportStatus("recovering", false, true, "required", false))
        assertEquals("background_start_restricted", VpnRecoveryCommandPolicy.reportStatus("recovering", false, true, "granted", true))
        assertEquals("monitoring_not_expected", VpnRecoveryCommandPolicy.reportStatus("recovering", false, false, "granted", false))
        assertEquals("succeeded", VpnRecoveryCommandPolicy.reportStatus("recovering", true, true, "granted", true))
        assertEquals("recovering", VpnRecoveryCommandPolicy.reportStatus("succeeded", false, true, "granted", false))
        assertEquals("failed", VpnRecoveryCommandPolicy.reportStatus("failed", true, true, "granted", false))
        assertEquals("monitoring_not_expected", VpnRecoveryCommandPolicy.result("monitoring_not_expected", true))
    }

    @Test fun missingServiceWakeRetainsLeaseAndEstablishmentDeadline() {
        val coordinator = VpnRecoveryCoordinator()
        val snapshot = VpnRecoverySnapshot(true, true, true, false)
        coordinator.requestWatchdogRecovery(snapshot, 0)
        assertEquals(8_000L, coordinator.remainingDelayMs(2_000))
        coordinator.recordFailure(10_000)
        coordinator.recordFailure(12_000)
        assertEquals(4_000L, coordinator.remainingDelayMs(13_000))
        assertEquals(VpnRecoveryAction.START_TUNNEL, coordinator.requestWatchdogRecovery(snapshot, 17_000))
    }
}
