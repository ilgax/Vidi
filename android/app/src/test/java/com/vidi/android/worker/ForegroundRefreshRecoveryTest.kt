package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ForegroundRefreshRecoveryTest {
    @Test
    fun successfulQueryEndIsReusedAsNextInclusiveBegin() {
        val previousEnd = 1_000_000L
        val nextNow = previousEnd + 500L
        assertEquals(
            previousEnd,
            foregroundQueryStartWallClockMs(
                nowWallClockMs = nextNow,
                needsFreshForeground = false,
                lastSuccessfulQueryEndWallClockMs = previousEnd,
            ),
        )
    }

    @Test
    fun delayedSuccessfulPollKeepsContinuousCoverage() {
        val previousEnd = 1_000_000L
        val nextNow = previousEnd + 5_000L
        val switchAt = previousEnd + 1_000L
        assertFalse(foregroundCoverageGapExceeded(nextNow, previousEnd))

        val queryStart = foregroundQueryStartWallClockMs(
            nowWallClockMs = nextNow,
            needsFreshForeground = false,
            lastSuccessfulQueryEndWallClockMs = previousEnd,
        )
        assertEquals(previousEnd, queryStart)

        val selector = ForegroundCandidateSelector(
            queryEvents = { begin, end ->
                if (switchAt >= begin && switchAt < end) {
                    listOf(ForegroundCandidateObservation("com.instagram.android", switchAt))
                } else {
                    emptyList()
                }
            },
            queryStats = { _, _ -> emptyList() },
        )
        val candidate = selector.select(
            knownForegroundPackage = "com.android.chrome",
            needsFreshForeground = false,
            queryStart = queryStart,
            queryEnd = nextNow,
        )
        assertEquals("com.instagram.android", candidate.packageName)
        assertEquals(ForegroundCandidateSource.USAGE_EVENT, candidate.source)
    }

    @Test
    fun coverageGapBeyondRecoveryBudgetRequiresFreshDiscovery() {
        val previousEnd = 1_000_000L
        val nextNow = previousEnd + ForegroundAppTracker.INITIAL_LOOKBACK_MS + 1L
        assertTrue(foregroundCoverageGapExceeded(nextNow, previousEnd))

        assertEquals(
            nextNow - ForegroundAppTracker.INITIAL_LOOKBACK_MS,
            foregroundQueryStartWallClockMs(
                nowWallClockMs = nextNow,
                needsFreshForeground = true,
                lastSuccessfulQueryEndWallClockMs = 0L,
            ),
        )
    }

    @Test
    fun largeForwardClockJumpIsTreatedAsCoverageLoss() {
        val previousEnd = 1_000_000L
        val jumpedNow = previousEnd + 5 * ForegroundAppTracker.INITIAL_LOOKBACK_MS
        assertTrue(foregroundCoverageGapExceeded(jumpedNow, previousEnd))
        assertFalse(foregroundWallClockMovedBackward(jumpedNow, previousEnd))
    }

    @Test
    fun eventExactlyAtPreviousExclusiveEndIsRecovered() {
        val previousEnd = 1_000_000L
        val nextNow = previousEnd + 500L
        val queryStart = foregroundQueryStartWallClockMs(
            nowWallClockMs = nextNow,
            needsFreshForeground = false,
            lastSuccessfulQueryEndWallClockMs = previousEnd,
        )
        val selector = ForegroundCandidateSelector(
            queryEvents = { begin, end ->
                if (previousEnd >= begin && previousEnd < end) {
                    listOf(ForegroundCandidateObservation("com.instagram.android", previousEnd))
                } else {
                    emptyList()
                }
            },
            queryStats = { _, _ -> emptyList() },
        )
        val candidate = selector.select(
            knownForegroundPackage = "com.android.chrome",
            needsFreshForeground = false,
            queryStart = queryStart,
            queryEnd = nextNow,
        )
        assertEquals("com.instagram.android", candidate.packageName)
        assertEquals(ForegroundCandidateSource.USAGE_EVENT, candidate.source)
    }

    @Test
    fun backwardWallClockRequiresFreshDiscovery() {
        assertTrue(
            foregroundWallClockMovedBackward(
                nowWallClockMs = 900_000L,
                lastSuccessfulQueryEndWallClockMs = 1_000_000L,
            ),
        )
        assertFalse(
            foregroundWallClockMovedBackward(
                nowWallClockMs = 1_000_000L,
                lastSuccessfulQueryEndWallClockMs = 1_000_000L,
            ),
        )
    }

    @Test
    fun clockDiscontinuityBoundaryRejectsPreRollbackState() {
        val state = ForegroundSnapshotState()
        val chrome = ForegroundCandidate(
            packageName = "com.android.chrome",
            observedAtWallClockMs = 1_000_000L,
            source = ForegroundCandidateSource.USAGE_EVENT,
        )
        assertTrue(state.acceptCandidate(chrome, 1_000L, 1_000_000L))

        state.invalidateForClockDiscontinuity(900_000L)
        val stale = chrome.copy(observedAtWallClockMs = 899_999L)
        assertFalse(state.acceptCandidate(stale, 1_500L, 900_100L))
    }

    @Test
    fun failedSteadyStateQueryForcesWideFreshDiscoveryWindow() {
        val failed = ForegroundCandidate(
            packageName = "com.android.chrome",
            observedAtWallClockMs = null,
            source = ForegroundCandidateSource.RETAINED_UNCONFIRMED,
            eventsQuerySucceeded = false,
        )

        val needsFresh = needsFreshForegroundAfterRefresh(
            currentNeedsFreshForeground = false,
            candidate = failed,
            acceptedCandidate = false,
        )

        assertTrue(needsFresh)

        val recoveryNow = 1_000_000L
        assertEquals(
            recoveryNow - ForegroundAppTracker.INITIAL_LOOKBACK_MS,
            foregroundQueryStartWallClockMs(
                nowWallClockMs = recoveryNow,
                needsFreshForeground = needsFresh,
                lastSuccessfulQueryEndWallClockMs = recoveryNow - 6_000L,
            ),
        )
    }

    @Test
    fun recoveryDiscoversSwitchThatWouldFallOutsideSteadyStateLookback() {
        val recoveryNow = 1_000_000L
        val switchAt = recoveryNow - 4_000L
        val recoveryStart = foregroundQueryStartWallClockMs(
            nowWallClockMs = recoveryNow,
            needsFreshForeground = true,
            lastSuccessfulQueryEndWallClockMs = recoveryNow - 6_000L,
        )
        assertTrue(switchAt >= recoveryStart)

        val selector = ForegroundCandidateSelector(
            queryEvents = { begin, end ->
                if (switchAt >= begin && switchAt < end) {
                    listOf(ForegroundCandidateObservation("com.instagram.android", switchAt))
                } else {
                    emptyList()
                }
            },
            queryStats = { _, _ -> emptyList() },
        )

        val candidate = selector.select(
            knownForegroundPackage = "com.android.chrome",
            needsFreshForeground = true,
            queryStart = recoveryStart,
            queryEnd = recoveryNow,
        )

        assertEquals("com.instagram.android", candidate.packageName)
        assertEquals(ForegroundCandidateSource.USAGE_EVENT, candidate.source)
        assertTrue(candidate.eventsQuerySucceeded)
        assertFalse(
            needsFreshForegroundAfterRefresh(
                currentNeedsFreshForeground = true,
                candidate = candidate,
                acceptedCandidate = true,
            ),
        )
    }

    @Test
    fun successfulStatsFallbackCanCompleteRecoveryEvenWhenEventsStillFail() {
        val recovered = ForegroundCandidate(
            packageName = "com.instagram.android",
            observedAtWallClockMs = 999_000L,
            source = ForegroundCandidateSource.USAGE_STATS,
            eventsQuerySucceeded = false,
        )

        assertFalse(
            needsFreshForegroundAfterRefresh(
                currentNeedsFreshForeground = true,
                candidate = recovered,
                acceptedCandidate = true,
            ),
        )
    }
}
