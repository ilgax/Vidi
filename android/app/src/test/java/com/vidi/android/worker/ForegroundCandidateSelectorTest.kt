package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ForegroundCandidateSelectorTest {
    @Test
    fun recentForegroundEventWinsOverKnownPackage() {
        val selector = selector(
            events = listOf(
                foregroundEvent("com.one", 1000L),
                foregroundEvent("com.two", 2000L),
            ),
            stats = listOf(stat("com.stale", 500L)),
        )
        val candidate = selector.select("com.known", false, 0L, 4000L)
        assertEquals("com.two", candidate.packageName)
        assertTrue(candidate.fresh)
        assertTrue(candidate.eventsQuerySucceeded)
    }

    @Test
    fun successfulEmptyEventQueryConfirmsRetainedForeground() {
        val selector = selector(events = emptyList(), stats = listOf(stat("com.old", 100L)))
        val candidate = selector.select("com.still-foreground", false, 0L, 2000L)
        assertEquals("com.still-foreground", candidate.packageName)
        assertEquals(ForegroundCandidateSource.RETAINED_CONFIRMED, candidate.source)
        assertTrue(candidate.confirmsRetainedForeground)
        assertTrue(candidate.eventsQuerySucceeded)
        assertFalse(candidate.fresh)
    }

    @Test
    fun failedEventQueryRetainsPackageWithoutConfirmingOrAdvancingCursor() {
        val selector = selector(
            events = emptyList(),
            stats = emptyList(),
            eventsFailure = RuntimeException("usage api unavailable"),
        )
        val candidate = selector.select("com.still-foreground", false, 0L, 2000L)
        assertEquals("com.still-foreground", candidate.packageName)
        assertEquals(ForegroundCandidateSource.RETAINED_UNCONFIRMED, candidate.source)
        assertFalse(candidate.confirmsRetainedForeground)
        assertFalse(candidate.eventsQuerySucceeded)
        assertFalse(candidate.fresh)
    }

    @Test
    fun freshDiscoveryWithNoRecentEventInvokesFallback() {
        val selector = selector(
            events = emptyList(),
            stats = listOf(stat("com.recovered", 3000L)),
        )
        val candidate = selector.select(null, true, 0L, 2000L)
        assertEquals("com.recovered", candidate.packageName)
        assertTrue(candidate.fresh)
        assertTrue(candidate.eventsQuerySucceeded)
    }

    @Test
    fun fallbackPicksMostRecentlyUsedPackage() {
        val selector = selector(
            events = emptyList(),
            stats = listOf(stat("com.old", 100L), stat("com.newest", 9000L)),
        )
        assertEquals("com.newest", selector.select(null, true, 0L, 2000L).packageName)
    }

    @Test
    fun oldForegroundNotTrustedAfterScreenOff() {
        val selector = selector(
            events = emptyList(),
            stats = listOf(stat("com.fallback", 5000L)),
        )
        val candidate = selector.select("com.cached-before", true, 0L, 2000L)
        assertEquals("com.fallback", candidate.packageName)
    }

    @Test
    fun serviceRestartWithAlreadyForegroundBlockedAppIsRediscovered() {
        val selector = selector(
            events = emptyList(),
            stats = listOf(stat("com.blocked-app", 42_000L)),
        )
        val candidate = selector.select(null, true, 0L, 2000L)
        assertEquals("com.blocked-app", candidate.packageName)
    }

    @Test
    fun emptyStatsSafelyReturnsNull() {
        val selector = selector(events = emptyList(), stats = emptyList())
        val candidate = selector.select(null, true, 0L, 2000L)
        assertNull(candidate.packageName)
        assertFalse(candidate.fresh)
    }

    @Test
    fun statsExceptionSafelyFallsBackToNull() {
        val selector = selector(
            events = emptyList(),
            stats = emptyList(),
            statsFailure = RuntimeException("usage access revoked"),
        )
        assertNull(selector.select(null, true, 0L, 2000L).packageName)
    }

    @Test
    fun eventsExceptionDuringFreshDiscoveryFallsBackToStatsWithoutSuccessfulEventCursor() {
        val selector = selector(
            events = emptyList(),
            stats = listOf(stat("com.recovered", 7000L)),
            eventsFailure = RuntimeException("usage api unavailable"),
        )
        val candidate = selector.select(null, true, 0L, 2000L)
        assertEquals("com.recovered", candidate.packageName)
        assertFalse(candidate.eventsQuerySucceeded)
    }

    @Test
    fun freshDiscoveryQueriesTheRecoveryWindowEvenWhenBeginExceedsEnd() {
        var lastEventsCall: Pair<Long, Long>? = null
        val selector = ForegroundCandidateSelector(
            queryEvents = { begin, end ->
                lastEventsCall = begin to end
                emptyList()
            },
            queryStats = { _, _ -> listOf(stat("com.unlocked-app", 9000L)) },
        )
        val candidate = selector.select(null, true, 9_000L, 9_000L)
        assertEquals(beginOf(lastEventsCall!!), 9_000L)
        assertEquals("com.unlocked-app", candidate.packageName)
    }

    private fun beginOf(pair: Pair<Long, Long>): Long = pair.first

    private fun selector(
        events: List<ForegroundCandidateObservation>,
        stats: List<ForegroundStatObservation>,
        eventsFailure: Throwable? = null,
        statsFailure: Throwable? = null,
    ): ForegroundCandidateSelector = ForegroundCandidateSelector(
        queryEvents = { _, _ ->
            eventsFailure?.let { throw it }
            events
        },
        queryStats = { _, _ ->
            statsFailure?.let { throw it }
            stats
        },
    )

    private fun foregroundEvent(packageName: String, atMillis: Long) =
        ForegroundCandidateObservation(packageName, atMillis)

    private fun stat(packageName: String, lastUsed: Long) =
        ForegroundStatObservation(packageName, lastUsed)
}
