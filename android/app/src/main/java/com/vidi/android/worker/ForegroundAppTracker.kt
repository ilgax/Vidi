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
 * The latest foreground-app state produced from Android Usage Access.
 *
 * Transition timestamps identify when Android last reported the package moving
 * to the foreground. Confirmation timestamps identify the last successful
 * foreground query that found no replacement package. App blocking can use a
 * best-effort UsageStats fallback, while DNS correlation additionally requires
 * that the current package was established by an actual UsageEvent.
 */
internal data class ForegroundAppSnapshot(
    val packageName: String?,
    val transitionObservedAtElapsedRealtimeMs: Long,
    val transitionObservedAtWallClockMs: Long,
    val confirmedAtElapsedRealtimeMs: Long,
    val confirmedAtWallClockMs: Long,
    val dnsCorrelationEligible: Boolean = true,
) {
    val observedAtElapsedRealtimeMs: Long
        get() = transitionObservedAtElapsedRealtimeMs
    val observedAtWallClockMs: Long
        get() = transitionObservedAtWallClockMs
}

/** Returns a snapshot only when its foreground state was recently confirmed. */
internal fun ForegroundAppSnapshot?.freshAt(
    nowElapsedRealtimeMs: Long,
    maxAgeMs: Long,
): ForegroundAppSnapshot? {
    val snapshot = this ?: return null
    val age = nowElapsedRealtimeMs - snapshot.confirmedAtElapsedRealtimeMs
    return snapshot.takeIf { age in 0..maxAgeMs }
}

/**
 * DNS correlation is stricter than app blocking: a UsageStats fallback remains
 * usable for blocking but cannot become teacher-visible browsing evidence until
 * a real foreground UsageEvent establishes that package.
 */
internal fun ForegroundAppSnapshot?.freshForDnsAt(
    nowElapsedRealtimeMs: Long,
    maxAgeMs: Long,
): ForegroundAppSnapshot? =
    freshAt(nowElapsedRealtimeMs, maxAgeMs)?.takeIf { it.dnsCorrelationEligible }

internal fun foregroundQueryStartWallClockMs(
    nowWallClockMs: Long,
    needsFreshForeground: Boolean,
    lastSuccessfulQueryEndWallClockMs: Long,
): Long = if (needsFreshForeground) {
    nowWallClockMs - ForegroundAppTracker.INITIAL_LOOKBACK_MS
} else if (lastSuccessfulQueryEndWallClockMs > 0L) {
    // UsageStatsManager.queryEvents(begin, end) is begin-inclusive and
    // end-exclusive. Keep the previous successful end as an actual coverage
    // cursor instead of truncating delayed polls to the normal 2-second
    // lookback. The caller resets to fresh discovery before this can exceed
    // INITIAL_LOOKBACK_MS.
    lastSuccessfulQueryEndWallClockMs
} else {
    nowWallClockMs - ForegroundAppTracker.EVENT_LOOKBACK_MS
}

internal fun foregroundWallClockMovedBackward(
    nowWallClockMs: Long,
    lastSuccessfulQueryEndWallClockMs: Long,
): Boolean = lastSuccessfulQueryEndWallClockMs > 0L &&
    nowWallClockMs < lastSuccessfulQueryEndWallClockMs

internal fun foregroundCoverageGapExceeded(
    nowWallClockMs: Long,
    lastSuccessfulQueryEndWallClockMs: Long,
): Boolean = lastSuccessfulQueryEndWallClockMs > 0L &&
    nowWallClockMs >= lastSuccessfulQueryEndWallClockMs &&
    nowWallClockMs - lastSuccessfulQueryEndWallClockMs > ForegroundAppTracker.INITIAL_LOOKBACK_MS

internal fun needsFreshForegroundAfterRefresh(
    currentNeedsFreshForeground: Boolean,
    candidate: ForegroundCandidate,
    acceptedCandidate: Boolean,
): Boolean = when {
    acceptedCandidate && candidate.packageName != null -> false
    !candidate.eventsQuerySucceeded -> true
    else -> currentNeedsFreshForeground
}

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
    fun invalidateForClockDiscontinuity(atWallClockMs: Long) {
        latest = null
        // Wall-clock timestamps before and after a manual/NTP rollback are not
        // comparable. Start a new boundary in the new clock domain and require
        // a genuinely newer observation before foreground trust resumes.
        invalidatedAtWallClockMs = atWallClockMs
    }

    @Synchronized
    fun clearPreservingBoundary() {
        latest = null
    }

    @Synchronized
    fun reset() {
        latest = null
        invalidatedAtWallClockMs = Long.MIN_VALUE
    }

    @Synchronized
    fun acceptCandidate(
        candidate: ForegroundCandidate,
        nowElapsedRealtimeMs: Long,
        nowWallClockMs: Long,
    ): Boolean {
        if (candidate.fresh && !candidate.packageName.isNullOrBlank()) {
            val observedAtWallClockMs = candidate.observedAtWallClockMs ?: return false
            if (observedAtWallClockMs > nowWallClockMs ||
                observedAtWallClockMs <= invalidatedAtWallClockMs
            ) {
                return false
            }
            val transitionElapsed =
                (nowElapsedRealtimeMs - (nowWallClockMs - observedAtWallClockMs)).coerceAtLeast(0L)
            latest = ForegroundAppSnapshot(
                packageName = candidate.packageName,
                transitionObservedAtElapsedRealtimeMs = transitionElapsed,
                transitionObservedAtWallClockMs = observedAtWallClockMs,
                confirmedAtElapsedRealtimeMs = nowElapsedRealtimeMs,
                confirmedAtWallClockMs = nowWallClockMs,
                dnsCorrelationEligible = candidate.source == ForegroundCandidateSource.USAGE_EVENT,
            )
            return true
        }

        if (candidate.confirmsRetainedForeground) {
            val current = latest ?: return false
            if (current.packageName != candidate.packageName ||
                current.transitionObservedAtWallClockMs <= invalidatedAtWallClockMs
            ) {
                return false
            }
            latest = current.copy(
                confirmedAtElapsedRealtimeMs = nowElapsedRealtimeMs,
                confirmedAtWallClockMs = nowWallClockMs,
            )
            return true
        }
        return false
    }
}

internal class ForegroundAppTracker(
    private val context: Context,
    private val parentScope: CoroutineScope,
    private val pollIntervalMs: Long = POLL_INTERVAL_MS,
    private val wallClockMs: () -> Long = { System.currentTimeMillis() },
    private val elapsedRealtimeMs: () -> Long = { SystemClock.elapsedRealtime() },
    private val reconcileEnforcement: () -> Unit = {},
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
    private val accessibility = AccessibilityForegroundState()
    @Volatile var accessibilityAvailable = false
        private set
    private var pollingJob: Job? = null
    private var knownForegroundPackage: String? = null
    private var needsFreshForeground = true
    private var lastSuccessfulQueryEndWallClockMs = 0L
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
        reset()
    }

    fun snapshot(): ForegroundAppSnapshot? {
        if (!isDeviceUsableForForeground()) {
            invalidateForLifecycle()
            return null
        }
        return accessibility.snapshot(accessibilityAvailable, snapshots.snapshot())
    }

    // Preserve the existing UsageEvents-only DNS evidence contract.
    fun dnsSnapshot(): ForegroundAppSnapshot? {
        if (!isDeviceUsableForForeground()) return null
        return snapshots.snapshot()
    }

    @Synchronized fun setAccessibilityAvailable(available: Boolean) {
        accessibilityAvailable = available
        if (!available) accessibility.clear()
        lifecycleWake.trySend(Unit)
    }

    @Synchronized fun onAccessibilityForeground(packageName: String) {
        if (!accessibilityAvailable || !isDeviceUsableForForeground()) return
        accessibility.accept(packageName, elapsedRealtimeMs(), wallClockMs())
    }

    @Synchronized
    internal fun refresh() {
        reconcileEnforcement()
        if (!isDeviceUsableForForeground()) {
            invalidateForLifecycle()
            return
        }
        if (usageAccessChecker.state() != "allowed") {
            clearForUnavailableUsageAccess()
            return
        }

        val nowWall = wallClockMs()
        when {
            foregroundWallClockMovedBackward(nowWall, lastSuccessfulQueryEndWallClockMs) ->
                invalidateForClockDiscontinuity(nowWall)
            foregroundCoverageGapExceeded(nowWall, lastSuccessfulQueryEndWallClockMs) ->
                invalidateForCoverageGap()
        }
        val queryStart = foregroundQueryStartWallClockMs(
            nowWallClockMs = nowWall,
            needsFreshForeground = needsFreshForeground,
            lastSuccessfulQueryEndWallClockMs = lastSuccessfulQueryEndWallClockMs,
        )
        val candidate = selector.select(
            knownForegroundPackage = knownForegroundPackage,
            needsFreshForeground = needsFreshForeground,
            queryStart = queryStart,
            queryEnd = nowWall,
            onWarning = { message, failure -> Log.w("ForegroundAppTracker", message, failure) },
        )
        if (candidate.eventsQuerySucceeded) {
            lastSuccessfulQueryEndWallClockMs = nowWall
        }
        val acceptedCandidate = snapshots.acceptCandidate(
            candidate = candidate,
            nowElapsedRealtimeMs = elapsedRealtimeMs(),
            nowWallClockMs = nowWall,
        )
        if (acceptedCandidate && candidate.packageName != null) {
            knownForegroundPackage = candidate.packageName
        }
        needsFreshForeground = needsFreshForegroundAfterRefresh(
            currentNeedsFreshForeground = needsFreshForeground,
            candidate = candidate,
            acceptedCandidate = acceptedCandidate,
        )
    }

    @Synchronized
    private fun invalidateForLifecycle() {
        accessibility.clear()
        knownForegroundPackage = null
        needsFreshForeground = true
        lastSuccessfulQueryEndWallClockMs = 0L
        snapshots.invalidate(wallClockMs())
    }

    @Synchronized
    private fun invalidateForClockDiscontinuity(nowWallClockMs: Long) {
        knownForegroundPackage = null
        needsFreshForeground = true
        lastSuccessfulQueryEndWallClockMs = 0L
        snapshots.invalidateForClockDiscontinuity(nowWallClockMs)
    }

    @Synchronized
    private fun invalidateForCoverageGap() {
        // We lost too much UsageEvents coverage to safely retain the old
        // package. Clear the snapshot without creating a lifecycle boundary so
        // fresh discovery may still use trustworthy events from the bounded
        // 30-second recovery window.
        knownForegroundPackage = null
        needsFreshForeground = true
        lastSuccessfulQueryEndWallClockMs = 0L
        snapshots.clearPreservingBoundary()
    }

    private fun isDeviceUsableForForeground(): Boolean =
        powerManager.isInteractive &&
            !keyguardManager.isKeyguardLocked &&
            (Build.VERSION.SDK_INT < Build.VERSION_CODES.N || userManager?.isUserUnlocked == true)

    @Synchronized
    private fun clearForUnavailableUsageAccess() {
        knownForegroundPackage = null
        needsFreshForeground = true
        lastSuccessfulQueryEndWallClockMs = 0L
        snapshots.clearPreservingBoundary()
    }

    @Synchronized
    private fun reset() {
        knownForegroundPackage = null
        needsFreshForeground = true
        lastSuccessfulQueryEndWallClockMs = 0L
        snapshots.reset()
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

/** Shared foreground arbitration; no new policy or event-upload path. */
internal class AccessibilityForegroundState {
    private var latest: ForegroundAppSnapshot? = null

    @Synchronized fun accept(packageName: String, elapsed: Long, wall: Long) {
        if (packageName.isBlank()) return
        val current = latest
        latest = if (current?.packageName == packageName) {
            current.copy(confirmedAtElapsedRealtimeMs = elapsed, confirmedAtWallClockMs = wall)
        } else ForegroundAppSnapshot(packageName, elapsed, wall, elapsed, wall, false)
    }

    @Synchronized fun clear() { latest = null }

    @Synchronized fun snapshot(available: Boolean, usage: ForegroundAppSnapshot?): ForegroundAppSnapshot? {
        val event = latest.takeIf { available } ?: return usage
        // UsageStats can reconcile a genuinely newer transition, never replay an older one
        // over a just-received Accessibility event. Duplicate reports keep one session.
        return if (usage != null && usage.packageName != event.packageName &&
            usage.transitionObservedAtElapsedRealtimeMs > event.confirmedAtElapsedRealtimeMs
        ) usage else event
    }
}
