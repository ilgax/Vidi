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
    fun successfulRetainedConfirmationKeepsChromeCorrelatableBeyondTransitionWindow() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptCandidate(chromeEvent(1_000L), 1_000L, 1_000L))

        assertTrue(state.acceptCandidate(confirmedChrome(), 2_500L, 2_500L))
        assertTrue(state.acceptCandidate(confirmedChrome(), 4_000L, 4_000L))

        val snapshot = state.snapshot()
        assertTrue(snapshot?.transitionObservedAtWallClockMs == 1_000L)
        assertTrue(snapshot?.confirmedAtWallClockMs == 4_000L)
        assertTrue(snapshot?.freshAt(5_999L, 2_000L)?.packageName == "com.android.chrome")
        assertTrue(snapshot?.freshForDnsAt(5_999L, 2_000L)?.packageName == "com.android.chrome")
    }

    @Test
    fun usageStatsFallbackRemainsAvailableToBlockingButNeverElevatesDnsTrust() {
        val state = ForegroundSnapshotState()
        val statsChrome = ForegroundCandidate(
            packageName = "com.android.chrome",
            observedAtWallClockMs = 1_000L,
            source = ForegroundCandidateSource.USAGE_STATS,
            eventsQuerySucceeded = false,
        )

        assertTrue(state.acceptCandidate(statsChrome, 1_000L, 1_000L))
        assertTrue(state.snapshot()?.freshAt(1_000L, 2_000L)?.packageName == "com.android.chrome")
        assertNull(state.snapshot()?.freshForDnsAt(1_000L, 2_000L))

        // A later successful empty UsageEvents poll may keep the fallback
        // useful for app blocking, but cannot manufacture DNS trust.
        assertTrue(state.acceptCandidate(confirmedChrome(), 1_500L, 1_500L))
        assertTrue(state.snapshot()?.freshAt(1_500L, 2_000L)?.packageName == "com.android.chrome")
        assertNull(state.snapshot()?.freshForDnsAt(1_500L, 2_000L))

        // Only a genuine foreground UsageEvent elevates the package for DNS.
        assertTrue(state.acceptCandidate(chromeEvent(2_000L), 2_000L, 2_000L))
        assertTrue(state.snapshot()?.freshForDnsAt(2_000L, 2_000L)?.packageName == "com.android.chrome")
    }

    @Test
    fun unconfirmedRetentionDoesNotExtendDnsFreshness() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        assertFalse(state.acceptCandidate(unconfirmedChrome(), 2_500L, 2_500L))
        assertNull(state.snapshot()?.freshForDnsAt(3_001L, 2_000L))
    }

    @Test
    fun unlockDoesNotReviveRetainedChromeButFreshDiscoveryDoes() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        state.invalidate(2_000L)

        assertFalse(state.acceptCandidate(confirmedChrome(), 2_100L, 2_100L))
        assertNull(state.snapshot())

        assertFalse(state.acceptCandidate(chromeEvent(1_999L), 2_100L, 2_100L))
        assertNull(state.snapshot())

        assertTrue(state.acceptCandidate(chromeEvent(2_101L), 2_101L, 2_101L))
        assertTrue(state.snapshot()?.freshForDnsAt(2_101L, 2_000L)?.packageName == "com.android.chrome")
    }

    @Test
    fun temporaryUsageAccessLossPreservesUnlockBoundary() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        state.invalidate(2_000L)

        // Temporary Usage Access loss clears the current snapshot but must not
        // erase the lifecycle boundary that rejects pre-unlock observations.
        state.clearPreservingBoundary()
        assertFalse(state.acceptCandidate(chromeEvent(1_900L), 2_100L, 2_100L))
        assertNull(state.snapshot())

        assertTrue(state.acceptCandidate(chromeEvent(2_101L), 2_101L, 2_101L))
        assertTrue(state.snapshot()?.packageName == "com.android.chrome")
    }

    @Test
    fun fullResetIsReservedForServiceLifetimeReset() {
        val state = ForegroundSnapshotState()
        state.invalidate(2_000L)
        state.reset()

        assertTrue(state.acceptCandidate(chromeEvent(1_900L), 2_100L, 2_100L))
        assertTrue(state.snapshot()?.packageName == "com.android.chrome")
    }

    @Test
    fun freshForegroundChangesRemainAvailableToAppBlockingAfterUnlock() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        state.invalidate(2_000L)

        val blockedApp = ForegroundCandidate(
            packageName = "com.example.blocked",
            observedAtWallClockMs = 2_100L,
            source = ForegroundCandidateSource.USAGE_EVENT,
        )
        assertTrue(state.acceptCandidate(blockedApp, 2_100L, 2_100L))
        assertTrue(state.snapshot()?.packageName == "com.example.blocked")
        assertTrue(state.snapshot()?.observedAtWallClockMs == 2_100L)
    }

    private fun assertLifecycleInvalidation() {
        val state = ForegroundSnapshotState()
        assertTrue(state.acceptCandidate(chromeEvent(1_000L), 1_000L, 1_000L))
        state.invalidate(1_100L)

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

    private fun confirmedChrome() = ForegroundCandidate(
        packageName = "com.android.chrome",
        observedAtWallClockMs = null,
        source = ForegroundCandidateSource.RETAINED_CONFIRMED,
    )

    private fun unconfirmedChrome() = ForegroundCandidate(
        packageName = "com.android.chrome",
        observedAtWallClockMs = null,
        source = ForegroundCandidateSource.RETAINED_UNCONFIRMED,
    )
}
