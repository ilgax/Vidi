package com.vidi.android.worker

import android.app.usage.UsageEvents
import android.app.usage.UsageStatsManager
import android.content.Context
import android.os.PowerManager
import android.os.SystemClock
import android.util.Log
import com.vidi.android.data.api.AppBlockAttempt
import com.vidi.android.data.api.AppBlockPolicy
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import java.time.Instant
import java.time.ZoneId
import java.util.UUID

internal class AppBlockMonitor(
    private val context: Context,
    private val deviceStore: DeviceStore,
    private val parentScope: CoroutineScope,
) {
    private val usageStats = context.getSystemService(Context.USAGE_STATS_SERVICE) as UsageStatsManager
    private val powerManager = context.getSystemService(Context.POWER_SERVICE) as PowerManager
    private val overlay = AppBlockOverlayController(context)
    private val quotaStore = deviceStore.appBlockQuotaStore()
    private val wake = Channel<Unit>(Channel.CONFLATED)
    private var policyJob: Job? = null
    private var monitorJob: Job? = null
    @Volatile
    private var policy: AppBlockPolicy? = null
    private var lastEventAt = 0L
    private var foregroundPackage: String? = null
    private var lastQuotaFlushElapsed = 0L
    private var lastQuotaFlushAt: Instant? = null
    private var quotaCounting = false
    private var shownPackage: String? = null
    private var shownReason: String? = null
    private val protectedPackages = AppBlockProtectedPackages.resolve(context)

    fun start() {
        if (policyJob != null) return
        policyJob = parentScope.launch {
            deviceStore.appBlockPolicyFlow.collectLatest { updated ->
                policy = updated
                wake.trySend(Unit)
            }
        }
    }

    fun startMonitoring() {
        if (monitorJob != null) return
        monitorJob = parentScope.launch(Dispatchers.Default) { runLoop() }
    }

    fun stop() {
        monitorJob?.cancel()
        policyJob?.cancel()
        monitorJob = null
        policyJob = null
        overlay.close()
        shownPackage = null
        shownReason = null
    }

    private suspend fun runLoop() {
        lastEventAt = System.currentTimeMillis() - INITIAL_LOOKBACK_MS
        while (parentScope.isActive) {
            val currentPolicy = policy
            if (currentPolicy == null || currentPolicy.apps.isEmpty()) {
                flushQuota()
                quotaCounting = false
                lastQuotaFlushElapsed = SystemClock.elapsedRealtime()
                lastQuotaFlushAt = Instant.now()
                clearBlocker()
                wake.receive()
                continue
            }
            if (!powerManager.isInteractive) {
                flushQuota()
                quotaCounting = false
                lastQuotaFlushElapsed = SystemClock.elapsedRealtime()
                lastQuotaFlushAt = Instant.now()
                clearBlocker()
                delay(SCREEN_OFF_POLL_MS)
                continue
            }

            val nowWall = System.currentTimeMillis()
            val events = usageStats.queryEvents(
                maxOf(lastEventAt + 1L, nowWall - EVENT_LOOKBACK_MS),
                nowWall,
            )
            val event = UsageEvents.Event()
            var latestPackage = foregroundPackage
            var latestTimestamp = lastEventAt
            while (events.hasNextEvent()) {
                events.getNextEvent(event)
                if (event.eventType == UsageEvents.Event.MOVE_TO_FOREGROUND ||
                    event.eventType == UsageEvents.Event.ACTIVITY_RESUMED
                ) {
                    latestPackage = event.packageName
                    latestTimestamp = maxOf(latestTimestamp, event.timeStamp)
                }
            }
            if (latestPackage == null) {
                latestPackage = usageStats.queryUsageStats(
                    UsageStatsManager.INTERVAL_DAILY,
                    nowWall - INITIAL_LOOKBACK_MS,
                    nowWall,
                ).maxByOrNull { it.lastTimeUsed }?.packageName
            }
            if (latestTimestamp > lastEventAt) lastEventAt = latestTimestamp
            if (latestPackage != foregroundPackage) {
                flushQuota()
                foregroundPackage = latestPackage
                quotaCounting = false
                lastQuotaFlushElapsed = SystemClock.elapsedRealtime()
                lastQuotaFlushAt = Instant.now()
            }
            evaluateForeground(currentPolicy, latestPackage)
            delay(POLL_INTERVAL_MS)
        }
    }

    private suspend fun evaluateForeground(currentPolicy: AppBlockPolicy, packageName: String?) {
        if (packageName.isNullOrBlank() || AppBlockProtectedPackages.isProtected(packageName, protectedPackages)) {
            flushQuota()
            quotaCounting = false
            lastQuotaFlushElapsed = SystemClock.elapsedRealtime()
            lastQuotaFlushAt = Instant.now()
            overlay.hide()
            shownPackage = null
            shownReason = null
            return
        }
        val app = currentPolicy.apps.firstOrNull { it.package_name == packageName }
        if (app == null) {
            flushQuota()
            quotaCounting = false
            lastQuotaFlushElapsed = SystemClock.elapsedRealtime()
            lastQuotaFlushAt = Instant.now()
            overlay.hide()
            shownPackage = null
            shownReason = null
            return
        }
        val zone = runCatching { ZoneId.of(currentPolicy.school_timezone) }
            .getOrDefault(ZoneId.of("UTC"))
        val now = Instant.now()
        val usage = quotaStore.usage(packageName, now, zone)
        val elapsedNow = SystemClock.elapsedRealtime()
        val activeDelta = if (quotaCounting) {
            (elapsedNow - lastQuotaFlushElapsed).coerceAtLeast(0L)
        } else {
            0L
        }
        val decision = AppBlockPolicyEngine.evaluate(
            currentPolicy,
            packageName,
            now,
            usage.copy(
                dailyMs = usage.dailyMs + activeDelta,
                weeklyMs = usage.weeklyMs + activeDelta,
            ),
            zone,
        )
        if (!decision.blocked) {
            if (!quotaCounting) {
                quotaCounting = true
                lastQuotaFlushElapsed = elapsedNow
                lastQuotaFlushAt = now
            } else {
                flushQuotaIfDue()
            }
            overlay.hide()
            shownPackage = null
            shownReason = null
            return
        }

        flushQuota()
        quotaCounting = false
        lastQuotaFlushElapsed = elapsedNow
        lastQuotaFlushAt = now
        val reason = decision.reason ?: "blocked"
        val label = app.app_label ?: resolveAppLabel(packageName)
        if (shownPackage != packageName || shownReason != reason) {
            deviceStore.queueAppBlockAttempt(
                AppBlockAttempt(
                    client_event_id = UUID.randomUUID().toString(),
                    package_name = packageName,
                    app_label = label,
                    attempted_at = now.toString(),
                    reason = reason,
                ),
            )
        }
        shownPackage = packageName
        shownReason = reason
        overlay.show(packageName, label, reason)
    }

    private fun clearBlocker() {
        overlay.hide()
        shownPackage = null
        shownReason = null
    }

    private fun resolveAppLabel(packageName: String): String = runCatching {
        context.packageManager.getApplicationLabel(
            context.packageManager.getApplicationInfo(packageName, 0),
        ).toString()
    }.getOrDefault(packageName)

    private suspend fun flushQuotaIfDue() {
        val nowElapsed = SystemClock.elapsedRealtime()
        if (quotaCounting && foregroundPackage != null && nowElapsed - lastQuotaFlushElapsed >= QUOTA_FLUSH_INTERVAL_MS) {
            flushQuota()
        }
    }

    private suspend fun flushQuota() {
        val packageName = foregroundPackage ?: return
        if (!quotaCounting) return
        val nowElapsed = SystemClock.elapsedRealtime()
        val delta = (nowElapsed - lastQuotaFlushElapsed).coerceAtLeast(0L)
        if (delta <= 0L) return
        val currentPolicy = policy ?: return
        val zone = runCatching { ZoneId.of(currentPolicy.school_timezone) }
            .getOrDefault(ZoneId.of("UTC"))
        val endedAt = Instant.now()
        val startedAt = lastQuotaFlushAt ?: endedAt
        try {
            quotaStore.add(packageName, startedAt, endedAt, zone)
            lastQuotaFlushAt = endedAt
            lastQuotaFlushElapsed = nowElapsed
        } catch (failure: Exception) {
            Log.w("AppBlockMonitor", "Failed to persist app quota", failure)
        }
    }

    private companion object {
        const val POLL_INTERVAL_MS = 1_000L
        const val EVENT_LOOKBACK_MS = 2_000L
        const val INITIAL_LOOKBACK_MS = 30_000L
        const val SCREEN_OFF_POLL_MS = 5_000L
        const val QUOTA_FLUSH_INTERVAL_MS = 1_000L
    }
}
