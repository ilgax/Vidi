package com.vidi.android.worker

import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ForegroundSnapshotStateTest {
    @Test
    fun screenOffInvalidatesChromeForDnsCorrelation() = assertLifecycleInvalidation()

    @Test
    fun keyguardLockInvalidatesChromeForDnsCorrelation() = assertLifecycleInvalidation()

    @Test
    fun userLockInvalidatesChromeForDnsCorrelation() = assertLifecycleInvalidation()

    @Test
    fun unlockDoesNotReviveRetainedChromeButFreshDiscoveryDoes() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptFreshCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        state.invalidate(2_000L) // screen-on/user-present boundary

        // ForegroundCandidateSelector's steady-state retention remains useful
        // to app blocking but must never re-enter the DNS-correlatable state.
        assertFalse(
            state.acceptFreshCandidate(
                ForegroundCandidate(
                    packageName = "com.android.chrome",
                    observedAtWallClockMs = null,
                    source = ForegroundCandidateSource.RETAINED,
                ),
                nowElapsedRealtimeMs = 2_100L,
                nowWallClockMs = 2_100L,
            ),
        )
        assertNull(state.snapshot())

        // A Usage Access record from before unlock is also rejected.
        assertFalse(state.acceptFreshCandidate(chromeEvent(1_999L), 2_100L, 2_100L))
        assertNull(state.snapshot())

        // App blocking and DNS can both consume the new foreground change.
        assertTrue(state.acceptFreshCandidate(chromeEvent(2_101L), 2_101L, 2_101L))
        assertTrue(state.snapshot()?.freshAt(2_101L, 2_000L)?.packageName == "com.android.chrome")
    }

    @Test
    fun freshForegroundChangesRemainAvailableToAppBlockingAfterUnlock() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptFreshCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        state.invalidate(2_000L)

        val blockedApp = ForegroundCandidate(
            packageName = "com.example.blocked",
            observedAtWallClockMs = 2_100L,
            source = ForegroundCandidateSource.USAGE_EVENT,
        )
        assertTrue(state.acceptFreshCandidate(blockedApp, 2_100L, 2_100L))
        // AppBlockMonitor consumes this same shared snapshot, so no separate
        // policy-owned foreground state needs to survive the lock boundary.
        assertTrue(state.snapshot()?.packageName == "com.example.blocked")
    }

    private fun assertLifecycleInvalidation() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptFreshCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        state.invalidate(1_100L)

        // Browser-aware classification sees no foreground after a lifecycle
        // gate, so lock-state DNS is necessarily UNKNOWN rather than browsing.
        val classifier = BrowserAwareDnsClassifier(
            foregroundSnapshot = state::snapshot,
            nowElapsedRealtimeMs = { 1_100L },
            nowWallClockMs = { 1_100L },
        )
        assertNull(state.snapshot())
        assertTrue(classifier.observe("reddit.com")?.classification == DnsTrafficClassification.UNKNOWN)
    }

    private fun chromeEvent(atWallClockMs: Long) = ForegroundCandidate(
        packageName = "com.android.chrome",
        observedAtWallClockMs = atWallClockMs,
        source = ForegroundCandidateSource.USAGE_EVENT,
    )
}
