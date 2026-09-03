package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.concurrent.TimeUnit

class VpnRecoveryPolicyTest {
    private fun snapshot(
        enrolled: Boolean = true,
        expected: Boolean = true,
        consent: Boolean = true,
        active: Boolean = false,
    ) = VpnRecoverySnapshot(enrolled, expected, consent, active)

    @Test
    fun inactiveEnrolledConsentedVpnRequestsWatchdogRestart() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 0L),
        )
    }

    @Test
    fun activeVpnDoesNotRequestRestart() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(active = true), nowMs = 0L),
        )
    }

    @Test
    fun intentionalStopDoesNotRequestRestart() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(expected = false), nowMs = 0L),
        )
    }

    @Test
    fun unenrolledDeviceDoesNotRequestRestart() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(enrolled = false), nowMs = 0L),
        )
    }

    @Test
    fun missingConsentShowsRepairWithoutStartingInBackground() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.SHOW_REPAIR,
            coordinator.requestWatchdogRecovery(snapshot(consent = false), nowMs = 0L),
        )
        assertEquals(
            VpnRecoveryAction.SHOW_REPAIR,
            coordinator.requestWatchdogRecovery(snapshot(consent = false), nowMs = 1_000L),
        )
    }

    @Test
    fun revokeSchedulesExactlyOnePromptRecoveryAttempt() {
        val coordinator = VpnRecoveryCoordinator()

        assertTrue(coordinator.schedulePromptRecovery())
        assertFalse(coordinator.schedulePromptRecovery())
        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestPromptRecovery(snapshot(), nowMs = 2_000L),
        )
        assertFalse(coordinator.schedulePromptRecovery())
    }

    @Test
    fun watchdogDoesNotDuplicateAnAttemptWhileTheFirstIsInFlight() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 0L),
        )
        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 1_000L),
        )
    }

    @Test
    fun repeatedFailuresUseBoundedBackoff() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 0L),
        )
        coordinator.recordFailure(nowMs = 0L)
        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 1_999L),
        )
        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 2_000L),
        )
        coordinator.recordFailure(nowMs = 2_000L)
        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 6_999L),
        )
        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 7_000L),
        )
    }

    @Test
    fun failedAttemptReturnsDelayForDurableFutureRetry() {
        val coordinator = VpnRecoveryCoordinator()

        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 0L),
        )
        assertEquals(2_000L, coordinator.recordFailure(nowMs = 0L))
        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 1_999L),
        )
        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 2_000L),
        )
    }

    @Test
    fun durableRetryRequestUsesTheReturnedFutureDelay() {
        val request = VpnRecoveryWorker.requestForDelay(2_000L)

        assertEquals(
            TimeUnit.SECONDS.toMillis(2),
            request.workSpec.initialDelay,
        )
    }

    @Test
    fun successfulEstablishmentResetsBackoffAndAllowsImmediateRecovery() {
        val coordinator = VpnRecoveryCoordinator()

        coordinator.requestWatchdogRecovery(snapshot(), nowMs = 0L)
        coordinator.recordFailure(nowMs = 0L)
        coordinator.recordSuccessfulEstablishment()

        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 1L),
        )
    }

    @Test
    fun consentRepairCanBeShownAgainAfterItWasDismissed() {
        val coordinator = VpnRecoveryCoordinator()

        assertTrue(coordinator.shouldShowRepairNotification(consentRequired = true))
        assertTrue(coordinator.shouldShowRepairNotification(consentRequired = true))
        assertTrue(coordinator.shouldShowRepairNotification())
        assertFalse(coordinator.shouldShowRepairNotification())
    }

    @Test
    fun watchdogWaitsForPromptRecoveryBeforeStartingItsOwnAttempt() {
        val coordinator = VpnRecoveryCoordinator()

        assertTrue(coordinator.schedulePromptRecovery())
        assertEquals(
            VpnRecoveryAction.NONE,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 0L),
        )
        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestPromptRecovery(snapshot(), nowMs = VpnRecoveryCoordinator.IMMEDIATE_RECOVERY_DELAY_MS),
        )
    }

    @Test
    fun recreatedServiceReleasesPromptSoWatchdogCanRecover() {
        val coordinator = VpnRecoveryCoordinator()

        assertTrue(coordinator.schedulePromptRecovery())
        coordinator.abandonPromptRecovery()

        assertEquals(
            VpnRecoveryAction.START_TUNNEL,
            coordinator.requestWatchdogRecovery(snapshot(), nowMs = 0L),
        )
    }
}
