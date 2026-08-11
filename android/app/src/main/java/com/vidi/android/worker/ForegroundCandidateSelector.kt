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
 * Steady-state callers pass [knownForegroundPackage]; fresh-state callers pass
 * null so the fallback can run.
 */
internal class ForegroundCandidateSelector(
    private val queryEvents: (beginTime: Long, endTime: Long) -> List<ForegroundCandidateObservation>,
    private val queryStats: (beginTime: Long, endTime: Long) -> List<ForegroundStatObservation>,
    private val elapsedRealtime: () -> Long = { android.os.SystemClock.elapsedRealtime() },
) {
    fun select(
        knownForegroundPackage: String?,
        needsFreshForeground: Boolean,
        queryStart: Long,
        queryEnd: Long,
        onWarning: (String, Throwable) -> Unit = { _, _ -> },
    ): ForegroundCandidate {
        val observations = runCatching { queryEvents(queryStart, queryEnd) }.getOrElse { failure ->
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
        var candidate = if (latestPackage != null || needsFreshForeground) {
            latestPackage
        } else {
            // Steady state without a fresh foreground event: retain the known
            // foreground package instead of demanding a new device event.
            knownForegroundPackage
        }
        if (candidate == null && needsFreshForeground) {
            candidate = runCatching { queryStats(queryStart, queryEnd) }.getOrElse { failure ->
                onWarning("Unable to query foreground usage stats", failure)
                emptyList()
            }.maxByOrNull { it.lastTimeUsed }?.packageName?.takeIf(String::isNotBlank)
        }
        return ForegroundCandidate(
            packageName = candidate,
            lastForegroundElapsedMs = elapsedRealtime(),
            fresh = candidate != null,
        )
    }
}

internal data class ForegroundCandidate(
    val packageName: String?,
    val lastForegroundElapsedMs: Long,
    val fresh: Boolean = false,
)
