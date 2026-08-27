package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ForegroundRefreshRecoveryTest {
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
                if (switchAt in begin..end) {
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
