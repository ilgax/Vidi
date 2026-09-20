package com.vidi.android.worker

import kotlinx.coroutines.CancellationException
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Regression tests for Android heartbeat error classification.
 *
 * Only HTTP 404 may erase local enrollment (MonitoringShutdown). 503/500
 * backend failures and transport exceptions must keep the enrollment intact
 * and retry.
 */
class HeartbeatOutcomeTest {

    @Test
    fun successOutcomeFor2xx() {
        assertEquals(CheckinOutcome.SUCCESS, checkinOutcomeFor(200, isSuccessful = true))
        assertEquals(CheckinOutcome.SUCCESS, checkinOutcomeFor(299, isSuccessful = true))
    }

    @Test
    fun only404MapsToDeviceRemoved() {
        assertEquals(CheckinOutcome.DEVICE_REMOVED, checkinOutcomeFor(404, isSuccessful = false))
    }

    @Test
    fun backendFailuresRetryWithoutClearingEnrollment() {
        // 503/500 (and any non-404 failure) must NEVER trigger the
        // MonitoringShutdown identity-clearing path.
        for (code in listOf(500, 502, 503, 504, 400, 401, 429, 408, 401, 409)) {
            assertEquals("HTTP $code must retry, not remove", CheckinOutcome.RETRY, checkinOutcomeFor(code, isSuccessful = false))
        }
    }

    @Test
    fun transportExceptionRetries() {
        // A thrown transport exception is handled by the worker's catch
        // branch (Result.retry()). The outcome mapping must never treat it
        // as removal; pinned here as the retry default for unexpected codes.
        assertEquals(CheckinOutcome.RETRY, checkinOutcomeFor(-1, isSuccessful = false))
        assertEquals(CheckinOutcome.RETRY, checkinOutcomeFor(0, isSuccessful = false))
    }

    @Test
    fun shutdownActionsOrder() {
        // MonitoringShutdown performs the exact required terminal sequence for
        // an authoritative removal: Secure Lock release first.
        val actions = mutableListOf<String>()
        val shutdown = MonitoringShutdown(
            releaseSecureLock = { actions += "release_secure_lock" },
            clearIdentity = { actions += "clear_identity" },
            clearMediaActivity = { actions += "clear_media_activity" },
            cancelHeartbeatWork = { actions += "cancel_heartbeat" },
            stopVpn = { actions += "stop_vpn" },
        )
        kotlinx.coroutines.runBlocking { shutdown.run() }
        assertEquals(
            listOf(
                "release_secure_lock",
                "clear_identity",
                "clear_media_activity",
                "cancel_heartbeat",
                "stop_vpn",
            ),
            actions,
        )
    }

    @Test
    fun mandatoryUpdateRefreshOnlyFollowsSuccessfulCheckin() {
        assertTrue(shouldRefreshMandatoryUpdatePolicy(CheckinOutcome.SUCCESS))
        assertFalse(shouldRefreshMandatoryUpdatePolicy(CheckinOutcome.DEVICE_REMOVED))
        assertFalse(shouldRefreshMandatoryUpdatePolicy(CheckinOutcome.RETRY))
    }

    @Test
    fun failedMandatoryUpdateRefreshIsBestEffort() {
        var failures = 0
        val completed = kotlinx.coroutines.runBlocking {
            runBestEffortMandatoryUpdateRefresh(
                refresh = { throw IllegalStateException("temporary failure") },
                onFailure = { failures += 1 },
            )
        }
        assertFalse(completed)
        assertEquals(1, failures)
    }

    @Test
    fun canceledMandatoryUpdateRefreshEscapesWithoutFailureCallback() {
        var failures = 0
        var cancellationEscaped = false
        try {
            kotlinx.coroutines.runBlocking {
                runBestEffortMandatoryUpdateRefresh(
                    refresh = { throw CancellationException("worker stopped") },
                    onFailure = { failures += 1 },
                )
            }
        } catch (_: CancellationException) {
            cancellationEscaped = true
        }
        assertTrue(cancellationEscaped)
        assertEquals(0, failures)
    }
}
