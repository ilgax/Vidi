package com.vidi.android.worker

import android.app.usage.UsageEvents

/** Parses MOVE_TO_FOREGROUND / ACTIVITY_RESUMED events into pure observations. */
internal fun parseForegroundEvents(events: UsageEvents?): List<ForegroundCandidateObservation> {
    if (events == null) return emptyList()
    val event = UsageEvents.Event()
    val out = ArrayList<ForegroundCandidateObservation>()
    while (events.hasNextEvent()) {
        events.getNextEvent(event)
        if (event.eventType == UsageEvents.Event.MOVE_TO_FOREGROUND ||
            event.eventType == UsageEvents.Event.ACTIVITY_RESUMED
        ) {
            out += ForegroundCandidateObservation(event.packageName, event.timeStamp)
        }
    }
    return out
}

/** Parsed foreground observation; pure data so JVM tests need no Android stubs. */
internal data class ForegroundCandidateObservation(
    val packageName: String?,
    val timestamp: Long,
)

/** Parsed usage-stat observation; pure data so JVM tests need no Android stubs. */
internal data class ForegroundStatObservation(
    val packageName: String?,
    val lastTimeUsed: Long,
)

/**
 * Selects the best foreground package candidate from a bounded window of
 * usage observations, with an explicit [needsFreshForeground] recovery path
 * that falls back to usage-stat aggregation when recent events cannot
 * identify the foreground app.
 *
 * Steady-state callers pass [knownForegroundPackage]. A successful event query
 * with no newer foreground transition confirms that package is still current;
 * a failed event query only retains it for app-block continuity and must not
 * extend DNS-correlation freshness or advance the successful event cursor.
 */
internal class ForegroundCandidateSelector(
    private val queryEvents: (beginTime: Long, endTime: Long) -> List<ForegroundCandidateObservation>,
    private val queryStats: (beginTime: Long, endTime: Long) -> List<ForegroundStatObservation>,
) {
    fun select(
        knownForegroundPackage: String?,
        needsFreshForeground: Boolean,
        queryStart: Long,
        queryEnd: Long,
        onWarning: (String, Throwable) -> Unit = { _, _ -> },
    ): ForegroundCandidate {
        val eventsResult = runCatching { queryEvents(queryStart, queryEnd) }
        val observations = eventsResult.getOrElse { failure ->
            onWarning("Unable to query foreground usage events", failure)
            emptyList()
        }
        var latestPackage: String? = null
        var latestTimestamp = 0L
        observations.forEach { observation ->
            if (!observation.packageName.isNullOrBlank() && observation.timestamp >= latestTimestamp) {
                latestPackage = observation.packageName
                latestTimestamp = observation.timestamp
            }
        }
        if (latestPackage != null) {
            return ForegroundCandidate(
                packageName = latestPackage,
                observedAtWallClockMs = latestTimestamp,
                source = ForegroundCandidateSource.USAGE_EVENT,
                eventsQuerySucceeded = true,
            )
        }

        if (!needsFreshForeground) {
            val retained = knownForegroundPackage?.takeIf(String::isNotBlank)
            return ForegroundCandidate(
                packageName = retained,
                observedAtWallClockMs = null,
                source = when {
                    retained == null -> ForegroundCandidateSource.NONE
                    eventsResult.isSuccess -> ForegroundCandidateSource.RETAINED_CONFIRMED
                    else -> ForegroundCandidateSource.RETAINED_UNCONFIRMED
                },
                eventsQuerySucceeded = eventsResult.isSuccess,
            )
        }

        val stat = runCatching { queryStats(queryStart, queryEnd) }.getOrElse { failure ->
            onWarning("Unable to query foreground usage stats", failure)
            emptyList()
        }.maxByOrNull { it.lastTimeUsed }
        return ForegroundCandidate(
            packageName = stat?.packageName?.takeIf(String::isNotBlank),
            observedAtWallClockMs = stat?.lastTimeUsed,
            source = if (stat?.packageName.isNullOrBlank()) {
                ForegroundCandidateSource.NONE
            } else {
                ForegroundCandidateSource.USAGE_STATS
            },
            eventsQuerySucceeded = eventsResult.isSuccess,
        )
    }
}

internal enum class ForegroundCandidateSource {
    USAGE_EVENT,
    USAGE_STATS,
    RETAINED_CONFIRMED,
    RETAINED_UNCONFIRMED,
    NONE,
}

internal data class ForegroundCandidate(
    val packageName: String?,
    /** Android wall-clock timestamp from the event/stat that produced this candidate. */
    val observedAtWallClockMs: Long?,
    val source: ForegroundCandidateSource,
    /** Whether the UsageEvents window was actually queried successfully. */
    val eventsQuerySucceeded: Boolean = source != ForegroundCandidateSource.RETAINED_UNCONFIRMED,
) {
    val fresh: Boolean
        get() = packageName != null &&
            (source == ForegroundCandidateSource.USAGE_EVENT ||
                source == ForegroundCandidateSource.USAGE_STATS)

    val confirmsRetainedForeground: Boolean
        get() = packageName != null && source == ForegroundCandidateSource.RETAINED_CONFIRMED
}
