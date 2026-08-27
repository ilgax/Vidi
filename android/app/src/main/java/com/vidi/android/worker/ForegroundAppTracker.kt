package com.vidi.android.worker

import android.app.usage.UsageStatsManager
import android.content.Context
import android.os.SystemClock
import android.util.Log
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch

/**
 * The latest foreground-app observation produced from Android Usage Access.
 *
 * The two clocks intentionally travel together: elapsed realtime is used for
 * short-lived local correlation, while wall clock makes diagnostics and
 * server-side representations understandable without uploading usage events.
 */
internal data class ForegroundAppSnapshot(
    val packageName: String?,
    val observedAtElapsedRealtimeMs: Long,
    val observedAtWallClockMs: Long,
)

/** Returns a snapshot only when it is fresh enough for correlation. */
internal fun ForegroundAppSnapshot?.freshAt(
    nowElapsedRealtimeMs: Long,
    maxAgeMs: Long,
): ForegroundAppSnapshot? {
    val snapshot = this ?: return null
    val age = nowElapsedRealtimeMs - snapshot.observedAtElapsedRealtimeMs
    return snapshot.takeIf { age in 0..maxAgeMs }
}

/**
 * Single service-lifetime source of foreground state for both app blocking
 * and browser-aware DNS classification. It deliberately owns the existing
 * UsageStatsManager / ForegroundCandidateSelector behavior rather than adding
 * a second foreground-discovery strategy or poller.
 */
internal class ForegroundAppTracker(
    context: Context,
    private val parentScope: CoroutineScope,
    private val pollIntervalMs: Long = POLL_INTERVAL_MS,
    private val wallClockMs: () -> Long = { System.currentTimeMillis() },
    private val elapsedRealtimeMs: () -> Long = { SystemClock.elapsedRealtime() },
) {
    companion object {
        const val POLL_INTERVAL_MS = 500L
        const val EVENT_LOOKBACK_MS = 2_000L
        const val INITIAL_LOOKBACK_MS = 30_000L
    }

    private val usageStats = context.getSystemService(Context.USAGE_STATS_SERVICE) as UsageStatsManager
    private val usageAccessChecker = UsageAccessChecker(context)
    private val selector = ForegroundCandidateSelector(
        queryEvents = { begin, end -> parseForegroundEvents(usageStats.queryEvents(begin, end)) },
        queryStats = { begin, end ->
            usageStats.queryUsageStats(
                UsageStatsManager.INTERVAL_DAILY,
                begin,
                end,
            ).map { stat -> ForegroundStatObservation(stat.packageName, stat.lastTimeUsed) }
        },
        elapsedRealtime = elapsedRealtimeMs,
    )

    @Volatile
    private var latest: ForegroundAppSnapshot? = null
    private var pollingJob: Job? = null
    private var knownForegroundPackage: String? = null
    private var needsFreshForeground = true
    private var lastQueryEndWallClockMs = 0L

    fun start() {
        if (pollingJob != null) return
        pollingJob = parentScope.launch {
            while (isActive) {
                refresh()
                delay(pollIntervalMs)
            }
        }
    }

    fun stop() {
        pollingJob?.cancel()
        pollingJob = null
        knownForegroundPackage = null
        needsFreshForeground = true
        latest = null
    }

    fun snapshot(): ForegroundAppSnapshot? = latest

    /**
     * Poll exactly once. Internal for focused JVM tests; production invokes it
     * only from the single tracker loop above.
     */
    internal fun refresh() {
        if (usageAccessChecker.state() != "allowed") {
            clear()
            return
        }

        val nowWall = wallClockMs()
        val queryStart = if (needsFreshForeground) {
            nowWall - INITIAL_LOOKBACK_MS
        } else {
            maxOf(lastQueryEndWallClockMs + 1L, nowWall - EVENT_LOOKBACK_MS)
        }
        val candidate = selector.select(
            knownForegroundPackage = knownForegroundPackage,
            needsFreshForeground = needsFreshForeground,
            queryStart = queryStart,
            queryEnd = nowWall,
            onWarning = { message, failure -> Log.w("ForegroundAppTracker", message, failure) },
        )
        lastQueryEndWallClockMs = nowWall
        val packageName = candidate.packageName
        if (packageName.isNullOrBlank()) {
            clear()
            return
        }

        knownForegroundPackage = packageName
        needsFreshForeground = false
        latest = ForegroundAppSnapshot(
            packageName = packageName,
            observedAtElapsedRealtimeMs = elapsedRealtimeMs(),
            observedAtWallClockMs = nowWall,
        )
    }

    private fun clear() {
        latest = null
        knownForegroundPackage = null
        needsFreshForeground = true
        lastQueryEndWallClockMs = 0L
    }
}
