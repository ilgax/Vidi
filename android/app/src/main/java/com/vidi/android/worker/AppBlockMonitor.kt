package com.vidi.android.worker

import android.app.KeyguardManager
import android.app.usage.UsageEvents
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
import com.vidi.android.R
import com.vidi.android.data.api.AppBlockAttempt
import com.vidi.android.data.api.AppBlockPolicy
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.UUID

internal class AppBlockMonitor(
    private val context: Context,
    private val deviceStore: DeviceStore,
    private val parentScope: CoroutineScope,
) {
    private val usageStats = context.getSystemService(Context.USAGE_STATS_SERVICE) as UsageStatsManager
    private val powerManager = context.getSystemService(Context.POWER_SERVICE) as PowerManager
    private val keyguardManager = context.getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager
    private val userManager = context.getSystemService(Context.USER_SERVICE) as? UserManager
    private val overlay = AppBlockOverlayController(context)
    private val quotaStore = deviceStore.appBlockQuotaStore()
    private val wake = Channel<Unit>(Channel.CONFLATED)
    private val wakeReceiver = object : BroadcastReceiver() {
        override fun onReceive(receiverContext: Context, intent: Intent) {
            wake.trySend(Unit)
        }
    }
    private var policyJob: Job? = null
    private var monitorJob: Job? = null
    private var wakeReceiverRegistered = false
    @Volatile
    private var policy: AppBlockPolicy? = null
    private var lastEventAt = 0L
    private var foregroundPackage: String? = null
    private var needsFreshForeground = true
    private var lastAppliedPolicyRevision: Long? = null
    private var lastQuotaFlushElapsed = 0L
    private var lastQuotaFlushAt: Instant? = null
    private var lastQuotaZone: ZoneId? = null
    private var quotaCounting = false
    private var shownPackage: String? = null
    private var shownReason: String? = null
    private val protectedPackages = AppBlockProtectedPackages.resolve(context)

    fun start() {
        if (policyJob != null) return
        registerWakeReceiver()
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
        unregisterWakeReceiver()
        monitorJob = null
        policyJob = null
        lastAppliedPolicyRevision = null
        overlay.close()
        shownPackage = null
        shownReason = null
    }

    private suspend fun runLoop() {
        lastEventAt = System.currentTimeMillis() - INITIAL_LOOKBACK_MS
        needsFreshForeground = true
        try {
            while (parentScope.isActive) {
                val currentPolicy = policy
                if (currentPolicy?.revision != lastAppliedPolicyRevision) {
                    flushQuota()
                    quotaCounting = false
                    resetQuotaClock()
                    lastAppliedPolicyRevision = currentPolicy?.revision
                }
                if (currentPolicy == null || currentPolicy.apps.isEmpty()) {
                    pauseAndForgetForeground()
                    awaitWake()
                    continue
                }
                if (!isUsableForAppBlocking()) {
                    pauseAndForgetForeground()
                    awaitWake()
                    continue
                }

                val nowWall = System.currentTimeMillis()
                val events = runCatching {
                    usageStats.queryEvents(
                        maxOf(lastEventAt + 1L, nowWall - EVENT_LOOKBACK_MS),
                        nowWall,
                    )
                }.getOrElse { failure ->
                    Log.w("AppBlockMonitor", "Unable to query foreground usage events", failure)
                    null
                }
                if (events == null) {
                    pauseAndForgetForeground()
                    delay(POLL_INTERVAL_MS)
                    continue
                }

                val event = UsageEvents.Event()
                var latestPackage = if (needsFreshForeground) null else foregroundPackage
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
                if (latestPackage == null && !needsFreshForeground) {
                    latestPackage = runCatching {
                        usageStats.queryUsageStats(
                            UsageStatsManager.INTERVAL_DAILY,
                            nowWall - INITIAL_LOOKBACK_MS,
                            nowWall,
                        ).maxByOrNull { it.lastTimeUsed }?.packageName
                    }.onFailure { failure ->
                        Log.w("AppBlockMonitor", "Unable to query foreground usage stats", failure)
                    }.getOrNull()
                }
                if (latestTimestamp > lastEventAt) lastEventAt = latestTimestamp
                if (latestPackage != null) needsFreshForeground = false
                if (latestPackage != foregroundPackage) {
                    flushQuota()
                    foregroundPackage = latestPackage
                    quotaCounting = false
                    resetQuotaClock()
                }
                try {
                    evaluateForeground(currentPolicy, latestPackage)
                } catch (failure: CancellationException) {
                    throw failure
                } catch (failure: Exception) {
                    Log.e("AppBlockMonitor", "App-block policy evaluation failed", failure)
                    stopCounting()
                    clearBlocker()
                }
                delay(POLL_INTERVAL_MS)
            }
        } finally {
            withContext(NonCancellable) {
                flushQuota()
            }
        }
    }

    private suspend fun evaluateForeground(currentPolicy: AppBlockPolicy, packageName: String?) {
        if (packageName.isNullOrBlank() || AppBlockProtectedPackages.isProtected(packageName, protectedPackages)) {
            stopCounting()
            clearBlocker()
            return
        }
        val app = currentPolicy.apps.firstOrNull { it.package_name == packageName }
        if (app == null) {
            stopCounting()
            clearBlocker()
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
                lastQuotaZone = zone
            } else {
                flushQuotaIfDue()
            }
            clearBlocker()
            return
        }

        flushQuota()
        quotaCounting = false
        resetQuotaClock()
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
        val availabilityMessage = AppBlockPolicyEngine.nextAvailableAt(
            currentPolicy,
            packageName,
            decision,
            now,
            zone,
        )?.let { availableAt ->
            context.getString(
                R.string.app_block_available_again,
                availabilityFormatter.format(availableAt.atZone(zone)),
            )
        }
        overlay.show(
            packageName,
            label,
            reasonMessage(reason),
            availabilityMessage,
        )
    }

    private suspend fun clearBlocker() {
        overlay.hide()
        shownPackage = null
        shownReason = null
    }

    private suspend fun stopCounting() {
        flushQuota()
        quotaCounting = false
        resetQuotaClock()
    }

    private suspend fun pauseAndForgetForeground() {
        stopCounting()
        foregroundPackage = null
        needsFreshForeground = true
        lastEventAt = System.currentTimeMillis()
        clearBlocker()
    }

    private suspend fun awaitWake() {
        withTimeoutOrNull(WAKE_RECHECK_MS) {
            wake.receive()
        }
    }

    private fun isUsableForAppBlocking(): Boolean =
        powerManager.isInteractive &&
            !keyguardManager.isKeyguardLocked &&
            (Build.VERSION.SDK_INT < Build.VERSION_CODES.N || userManager?.isUserUnlocked == true)

    private fun registerWakeReceiver() {
        if (wakeReceiverRegistered) return
        val filter = IntentFilter().apply {
            addAction(Intent.ACTION_SCREEN_ON)
            addAction(Intent.ACTION_SCREEN_OFF)
            addAction(Intent.ACTION_USER_PRESENT)
            addAction(Intent.ACTION_USER_UNLOCKED)
        }
        runCatching {
            ContextCompat.registerReceiver(
                context,
                wakeReceiver,
                filter,
                ContextCompat.RECEIVER_NOT_EXPORTED,
            )
            wakeReceiverRegistered = true
        }.onFailure { failure ->
            Log.w("AppBlockMonitor", "Failed to register app-block wake receiver", failure)
        }
    }

    private fun unregisterWakeReceiver() {
        if (!wakeReceiverRegistered) return
        runCatching { context.unregisterReceiver(wakeReceiver) }
            .onFailure { failure ->
                Log.w("AppBlockMonitor", "Failed to unregister app-block wake receiver", failure)
            }
        wakeReceiverRegistered = false
    }

    private fun resetQuotaClock() {
        lastQuotaFlushElapsed = SystemClock.elapsedRealtime()
        lastQuotaFlushAt = Instant.now()
        lastQuotaZone = null
    }

    private fun reasonMessage(reason: String): String = when (reason) {
        "temporarily_blocked" -> context.getString(R.string.app_block_reason_temporarily_blocked)
        "always_blocked" -> context.getString(R.string.app_block_reason_always_blocked)
        "curfew" -> context.getString(R.string.app_block_reason_curfew)
        "daily_limit" -> context.getString(R.string.app_block_reason_daily_limit)
        "weekly_limit" -> context.getString(R.string.app_block_reason_weekly_limit)
        else -> context.getString(R.string.app_block_message)
    }

    private fun resolveAppLabel(packageName: String): String = runCatching {
        context.packageManager.getApplicationLabel(
            context.packageManager.getApplicationInfo(packageName, 0),
        ).toString()
    }.getOrDefault(packageName)

    private suspend fun flushQuotaIfDue() {
        val nowElapsed = SystemClock.elapsedRealtime()
        if (quotaCounting && foregroundPackage != null &&
            nowElapsed - lastQuotaFlushElapsed >= QUOTA_FLUSH_INTERVAL_MS
        ) {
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
        val zone = lastQuotaZone ?: runCatching { ZoneId.of(currentPolicy.school_timezone) }
            .getOrDefault(ZoneId.of("UTC"))
        val startedAt = lastQuotaFlushAt ?: Instant.now()
        try {
            quotaStore.add(packageName, startedAt, delta, zone)
            lastQuotaFlushAt = Instant.now()
            lastQuotaFlushElapsed = nowElapsed
        } catch (failure: Exception) {
            Log.w("AppBlockMonitor", "Failed to persist app quota", failure)
        }
    }

    private companion object {
        const val POLL_INTERVAL_MS = 1_000L
        const val EVENT_LOOKBACK_MS = 2_000L
        const val INITIAL_LOOKBACK_MS = 30_000L
        const val WAKE_RECHECK_MS = 30_000L
        const val QUOTA_FLUSH_INTERVAL_MS = 30_000L
        val availabilityFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm")
    }
}
