package com.vidi.android.worker

import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Test

class ScreenTimeWorkerPolicyTest {
    private val now = Instant.parse("2026-08-01T12:00:00Z")
    private val expiry = Instant.parse("2026-08-01T12:10:00Z")

    @Test
    fun expiryWinsAndPreventsCollectionOrUpload() {
        assertEquals(
            ScreenTimeWorkDecision.EXPIRED,
            ScreenTimeWorkerPolicy.decide(
                now = expiry,
                expiresAt = expiry,
                networkAvailable = false,
                deviceLocked = true,
                usageAccessState = "allowed",
            ),
        )
    }

    @Test
    fun offlineAndLockedRequestsRetryUntilExpiry() {
        assertEquals(
            ScreenTimeWorkDecision.RETRY,
            ScreenTimeWorkerPolicy.decide(now, expiry, networkAvailable = false, deviceLocked = false, "allowed"),
        )
        assertEquals(
            ScreenTimeWorkDecision.RETRY,
            ScreenTimeWorkerPolicy.decide(now, expiry, networkAvailable = true, deviceLocked = true, "allowed"),
        )
    }

    @Test
    fun onlyConfirmedDeniedUsageAccessReportsPermissionDenied() {
        assertEquals(
            ScreenTimeWorkDecision.PERMISSION_DENIED,
            ScreenTimeWorkerPolicy.decide(now, expiry, true, false, "denied"),
        )
        assertEquals(
            ScreenTimeWorkDecision.RETRY,
            ScreenTimeWorkerPolicy.decide(now, expiry, true, false, "unknown"),
        )
        assertEquals(
            ScreenTimeWorkDecision.PERMISSION_DENIED,
            ScreenTimeWorkerPolicy.decide(now, expiry, true, true, "denied"),
        )
    }

    @Test
    fun allowedUsageAccessIsTheOnlyStateThatCollects() {
        assertEquals(
            ScreenTimeWorkDecision.COLLECT,
            ScreenTimeWorkerPolicy.decide(now, expiry, true, false, "allowed"),
        )
    }
}
