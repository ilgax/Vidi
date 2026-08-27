package com.vidi.android.worker

import android.app.KeyguardManager
import android.app.usage.UsageStatsManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.Build
import android.os.PowerManager
import android.os.SystemClock
import android.os.UserManager
import android.util.Log
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull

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
 * Retains the real timestamp of a Usage Access observation. A retained
 * package remains useful to app blocking, but it is never turned into a new
 * DNS-correlatable observation merely because the tracker polled again.
 *
 * A lifecycle invalidation records a boundary. Observations from before that
 * boundary cannot revive a browser after screen-off, keyguard lock, or user
 * lock; a genuinely new Usage Access event/stat is required.
 */
internal class ForegroundSnapshotState {
    private var latest: ForegroundAppSnapshot? = null
    private var invalidatedAtWallClockMs = Long.MIN_VALUE

    @Synchronized
    fun snapshot(): ForegroundAppSnapshot? = latest

    @Synchronized
    fun invalidate(atWallClockMs: Long) {
        latest = null
        invalidatedAtWallClockMs = maxOf(invalidatedAtWallClockMs, atWallClockMs)
    }

    @Synchronized
    fun clear() {
        latest = null
        invalidatedAtWallClockMs = Long.MIN_VALUE
    }

    @Synchronized
    fun acceptFreshCandidate(
        candidate: ForegroundCandidate,
        nowElapsedRealtimeMs: Long,
        nowWallClockMs: Long,
    ): Boolean {
        if (!candidate.fresh || candidate.packageName.isNullOrBlank()) return false
        val observedAtWallClockMs = candidate.observedAtWallClockMs ?: return false
        // Usage events normally fall inside the requested window. Reject an
        // impossible future timestamp and, after an unlock boundary, every
        // event/stat that belongs to the locked interval.
        if (observedAtWallClockMs > nowWallClockMs ||
            observedAtWallClockMs <= invalidatedAtWallClockMs
        ) {
            return false
        }
        val observedAtElapsedRealtimeMs =
            (nowElapsedRealtimeMs - (nowWallClockMs - observedAtWallClockMs)).coerceAtLeast(0L)
        latest = ForegroundAppSnapshot(
            packageName = candidate.packageName,
            observedAtElapsedRealtimeMs = observedAtElapsedRealtimeMs,
            observedAtWallClockMs = observedAtWallClockMs,
        )
        return true
    }
}

/**
 * Single service-lifetime source of foreground state for both app blocking
 * and browser-aware DNS classification. It deliberately owns the existing
 * UsageStatsManager / ForegroundCandidateSelector behavior rather than adding
 * a second foreground-discovery strategy or poller.
 */
internal class ForegroundAppTracker(
    private val context: Context,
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
    private val powerManager = context.getSystemService(Context.POWER_SERVICE) as PowerManager
    private val keyguardManager = context.getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager
    private val userManager = context.getSystemService(Context.USER_SERVICE) as? UserManager
    private val selector = ForegroundCandidateSelector(
        queryEvents = { begin, end -> parseForegroundEvents(usageStats.queryEvents(begin, end)) },
        queryStats = { begin, end ->
            usageStats.queryUsageStats(
                UsageStatsManager.INTERVAL_DAILY,
                begin,
                end,
            ).map { stat -> ForegroundStatObservation(stat.packageName, stat.lastTimeUsed) }
        },
    )

    private val snapshots = ForegroundSnapshotState()
    private var pollingJob: Job? = null
    private var knownForegroundPackage: String? = null
    private var needsFreshForeground = true
    private var lastQueryEndWallClockMs = 0L
    private val lifecycleWake = Channel<Unit>(Channel.CONFLATED)
    private var lifecycleReceiverRegistered = false
    private val lifecycleReceiver = object : BroadcastReceiver() {
        override fun onReceive(receiverContext: Context, intent: Intent) {
            when (intent.action) {
                Intent.ACTION_SCREEN_OFF -> invalidateForLifecycle()
                Intent.ACTION_SCREEN_ON,
                Intent.ACTION_USER_PRESENT,
                Intent.ACTION_USER_UNLOCKED,
                -> invalidateForLifecycle()
            }
            // The next discovery happens immediately after the relevant
            // lifecycle transition rather than waiting for the 500 ms poll.
            lifecycleWake.trySend(Unit)
        }
    }

    fun start() {
        if (pollingJob != null) return
        registerLifecycleReceiver()
        pollingJob = parentScope.launch {
            while (isActive) {
                refresh()
                withTimeoutOrNull(pollIntervalMs) { lifecycleWake.receive() }
            }
        }
    }

    fun stop() {
        pollingJob?.cancel()
        pollingJob = null
        unregisterLifecycleReceiver()
        clear()
    }

    fun snapshot(): ForegroundAppSnapshot? {
        // A DNS request can arrive between polls. Check readiness here too so
        // a just-locked device cannot borrow a pre-lock browser snapshot.
        if (!isDeviceUsableForForeground()) {
            invalidateForLifecycle()
            return null
        }
        return snapshots.snapshot()
    }

    /**
     * Poll exactly once. Internal for focused JVM tests; production invokes it
     * only from the single tracker loop above.
     */
    @Synchronized
    internal fun refresh() {
        if (!isDeviceUsableForForeground()) {
            invalidateForLifecycle()
            return
        }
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
        val acceptedFreshCandidate = snapshots.acceptFreshCandidate(
            candidate = candidate,
            nowElapsedRealtimeMs = elapsedRealtimeMs(),
            nowWallClockMs = nowWall,
        )
        if (acceptedFreshCandidate) {
            knownForegroundPackage = candidate.packageName
            needsFreshForeground = false
        }
    }

    @Synchronized
    private fun invalidateForLifecycle() {
        knownForegroundPackage = null
        needsFreshForeground = true
        lastQueryEndWallClockMs = 0L
        snapshots.invalidate(wallClockMs())
    }

    private fun isDeviceUsableForForeground(): Boolean =
        powerManager.isInteractive &&
            !keyguardManager.isKeyguardLocked &&
            (Build.VERSION.SDK_INT < Build.VERSION_CODES.N || userManager?.isUserUnlocked == true)

    @Synchronized
    private fun clear() {
        knownForegroundPackage = null
        needsFreshForeground = true
        lastQueryEndWallClockMs = 0L
        snapshots.clear()
    }

    private fun registerLifecycleReceiver() {
        if (lifecycleReceiverRegistered) return
        val filter = IntentFilter().apply {
            addAction(Intent.ACTION_SCREEN_ON)
            addAction(Intent.ACTION_SCREEN_OFF)
            addAction(Intent.ACTION_USER_PRESENT)
            addAction(Intent.ACTION_USER_UNLOCKED)
        }
        runCatching {
            ContextCompat.registerReceiver(
                context,
                lifecycleReceiver,
                filter,
                ContextCompat.RECEIVER_NOT_EXPORTED,
            )
            lifecycleReceiverRegistered = true
        }.onFailure { failure ->
            Log.w("ForegroundAppTracker", "Failed to register lifecycle receiver", failure)
        }
    }

    private fun unregisterLifecycleReceiver() {
        if (!lifecycleReceiverRegistered) return
        runCatching { context.unregisterReceiver(lifecycleReceiver) }
            .onFailure { failure ->
                Log.w("ForegroundAppTracker", "Failed to unregister lifecycle receiver", failure)
            }
        lifecycleReceiverRegistered = false
    }
}
