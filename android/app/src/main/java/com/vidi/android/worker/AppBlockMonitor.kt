package com.vidi.android.worker

import android.app.KeyguardManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.Build
import android.os.PowerManager
import android.os.SystemClock
import android.os.UserManager
import android.provider.Settings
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
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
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
    private val foregroundAppTracker: ForegroundAppTracker,
    private val secureLockActive: () -> Boolean = { false },
    private val onPolicyActiveChanged: (Boolean) -> Unit = {},
) {
    companion object {
        @Volatile
        private var instance: AppBlockMonitor? = null

        fun reloadTrustedTime(serverTime: Instant, anchorElapsed: Long) {
            instance?.policyClock?.reanchor(serverTime, anchorElapsed)
        }

        // Compatibility aliases for existing app-block timing contracts. The
        // shared tracker is now the single owner of foreground discovery.
        const val POLL_INTERVAL_MS = ForegroundAppTracker.POLL_INTERVAL_MS
        const val EVENT_LOOKBACK_MS = ForegroundAppTracker.EVENT_LOOKBACK_MS
        const val INITIAL_LOOKBACK_MS = ForegroundAppTracker.INITIAL_LOOKBACK_MS
        const val WAKE_RECHECK_MS = 30_000L
        const val QUOTA_FLUSH_INTERVAL_MS = 30_000L
        val availabilityFormatter: DateTimeFormatter = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm")
    }

    private val powerManager = context.getSystemService(Context.POWER_SERVICE) as PowerManager
    private val keyguardManager = context.getSystemService(Context.KEYGUARD_SERVICE) as KeyguardManager
    private val userManager = context.getSystemService(Context.USER_SERVICE) as? UserManager
    private val usageAccessChecker = UsageAccessChecker(context)
    private val overlay = AppBlockOverlayController(context, parentScope, deviceStore)
    private val access = AppAccessController(context, deviceStore)
    private val quotaStore = deviceStore.appBlockQuotaStore()
    private val policyClock = TrustedPolicyClock()
    private val quota = QuotaSessionTracker(
        nowElapsed = { SystemClock.elapsedRealtime() },
    )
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
    @Volatile
    private var bypassBlocking = false
    private var lastAppliedPolicyRevision: Long? = null
    private var lastReadiness: AppBlockReadiness? = null
    @Volatile private var shownPackage: String? = null
    private var shownReason: String? = null
    private val protectedPackages = AppBlockProtectedPackages.resolve(context)
    // This is app-block session state only. The reusable tracker remains live
    // when no policy applies so DNS classification never depends on policy
    // lifecycle.
    private var appBlockForegroundPackage: String? = null

    fun start() {
        if (policyJob != null) return
        instance = this
        registerWakeReceiver()
        policyJob = parentScope.launch {
            policyClock.reload(deviceStore.trustedTimeAnchor())
            deviceStore.appBlockPolicyFlow
                .combine(deviceStore.bypassBlockingFlow) { updated, bypass ->
                    updated to bypass
                }
                .collectLatest { (updated, bypass) ->
                    val wasActive = hasActivePolicy()
                    policy = updated
                    bypassBlocking = bypass
                    val isActive = hasActivePolicy()
                    if (wasActive != isActive) onPolicyActiveChanged(isActive)
                    wake.trySend(Unit)
                }
        }
    }

    /** Whether a non-empty app-block policy currently requires enforcement. */
    fun hasActivePolicy(): Boolean = policy?.apps?.isNotEmpty() == true

    fun startMonitoring() {
        if (monitorJob != null) return
        monitorJob = parentScope.launch(Dispatchers.Default) { runLoop() }
    }

    fun foregroundChanged() { wake.trySend(Unit) }
    fun isShowingBlocker(): Boolean = shownPackage != null

    /**
     * Tunnel-lifetime stop: cancels the foreground evaluation loop and hides
     * any blocker overlay, but keeps the policy-cache job and wake receiver
     * alive so a tunnel RESTART can resume monitoring immediately with the
     * current policy. Never call this for the final service shutdown — use
     * [stop] so the broadcast receiver is unregistered too.
     */
    fun stopMonitoring() {
        monitorJob?.cancel()
        monitorJob = null
        lastAppliedPolicyRevision = null
        lastReadiness = null
        overlay.close()
        shownPackage = null
        shownReason = null
    }

    fun stop() {
        stopMonitoring()
        policyJob?.cancel()
        unregisterWakeReceiver()
        policyJob = null
        instance = null
    }

    private suspend fun runLoop() {
        try {
            while (parentScope.isActive) {
                if (secureLockActive()) {
                    pauseAppBlocking()
                    awaitWake()
                    continue
                }
                val currentPolicy = policy
                if (currentPolicy?.revision != lastAppliedPolicyRevision) {
                    flushQuota(resume = false)
                    quota.discard()
                    lastAppliedPolicyRevision = currentPolicy?.revision
                }
                if (currentPolicy == null || currentPolicy.apps.isEmpty()) {
                    lastReadiness = null
                    pauseAppBlocking()
                    awaitWake()
                    continue
                }

                val readiness = AppBlockReadinessPolicy.resolve(
                    usageAccessState = usageAccessChecker.state(),
                    overlayAllowed = Settings.canDrawOverlays(context),
                    accessibilityAvailable = foregroundAppTracker.accessibilityAvailable,
                )
                if (readiness != lastReadiness) {
                    lastReadiness = readiness
                    if (readiness != AppBlockReadiness.READY) {
                        Log.w("AppBlockMonitor", "App blocking unavailable: $readiness")
                        HeartbeatWorker.triggerNow(context.applicationContext)
                    }
                }
                if (readiness != AppBlockReadiness.READY || !isUsableForAppBlocking()) {
                    pauseAppBlocking()
                    awaitWake()
                    continue
                }

                val snapshot = foregroundAppTracker.snapshot()
                if (snapshot?.packageName == null) {
                    pauseAppBlocking()
                    withTimeoutOrNull(POLL_INTERVAL_MS) { wake.receive() }
                    continue
                }
                if (snapshot.observedAtElapsedRealtimeMs >= lastSessionStartElapsed) {
                    lastSessionStartElapsed = snapshot.observedAtElapsedRealtimeMs
                    onCandidateChanged(snapshot.packageName, snapshot.observedAtElapsedRealtimeMs)
                }

                try {
                    evaluateForeground(currentPolicy, snapshot.packageName)
                } catch (failure: CancellationException) {
                    throw failure
                } catch (failure: Exception) {
                    Log.e("AppBlockMonitor", "App-block policy evaluation failed", failure)
                    stopCounting()
                    clearBlocker()
                }
                withTimeoutOrNull(POLL_INTERVAL_MS) { wake.receive() }
            }
        } finally {
            withContext(NonCancellable) {
                flushQuota(resume = false)
            }
        }
    }

    private var lastSessionStartElapsed = 0L
    private var sessionBoundaryElapsed = 0L
    private var sessionStartedAt: Instant? = null

    private suspend fun onCandidateChanged(packageName: String?, candidateElapsed: Long) {
        if (packageName == appBlockForegroundPackage) return
        flushQuota(resume = false)
        appBlockForegroundPackage = packageName
        sessionBoundaryElapsed = candidateElapsed
        sessionStartedAt = try {
            trustedNow().asInstantOrNull() ?: bestEffortNow()
        } catch (_: Throwable) {
            bestEffortNow()
        }
        quota.discard()
    }

    private fun activeSessionStartedAt(): Instant {
        val started = sessionStartedAt ?: trustedNow().asInstantOrNull() ?: bestEffortNow()
        sessionStartedAt = started
        return started
    }

    private fun bestEffortNow(): Instant = Instant.now()

    private fun trustedNow(): TrustedPolicyTime =
        try {
            policyClock.currentNow()
        } catch (failure: Throwable) {
            Log.w("AppBlockMonitor", "Trusted policy clock unavailable", failure)
            TrustedPolicyTime.Unavailable("clock failure")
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
        val trustedNow = trustedNow()
        val elapsedNow = SystemClock.elapsedRealtime()
        val activeDelta = quota.accumulatedMs(elapsedNow)
        val stagedUsage = usageWithPending(zone)?.let { pending ->
            pending.copy(
                dailyMs = pending.dailyMs + activeDelta,
                weeklyMs = pending.weeklyMs + activeDelta,
            )
        } ?: AppBlockUsage()
        val decision = AppBlockPolicyEngine.evaluate(
            currentPolicy,
            packageName,
            trustedNow,
            stagedUsage,
            zone,
        )
        val enforcementDecision = BlockingBypassPolicy.finalAppBlockDecision(
            decision = decision,
            bypassBlocking = bypassBlocking,
        )
        val accessState = if (enforcementDecision.blocked && app.allow_access_requests) access.check(packageName) else false to null
        if (!enforcementDecision.blocked || accessState.first) {
            if (!quotaCounting()) {
                quota.begin(packageName, activeSessionStartedAt(), zone)
            } else {
                flushQuotaIfDue()
            }
            clearBlocker()
            return
        }

        flushQuota(resume = false)
        quota.discard()
        val reason = decision.reason ?: "blocked"
        val label = app.app_label ?: resolveAppLabel(packageName)
        if (shouldQueueAppBlockAttempt(shownPackage, shownReason, packageName, reason)) {
            deviceStore.queueAppBlockAttempt(
                AppBlockAttempt(
                    client_event_id = UUID.randomUUID().toString(),
                    package_name = packageName,
                    app_label = label,
                    attempted_at = (trustedNow.asInstantOrNull() ?: bestEffortNow()).toString(),
                    reason = reason,
                ),
            )
        }
        shownPackage = packageName
        shownReason = reason
        val boundaryReason = AppBlockPolicyEngine.restrictionBoundaryReason(reason)
        val boundaryMessage = boundaryReason?.let { reasonKey ->
            AppBlockPolicyEngine.restrictionBoundary(
                currentPolicy,
                packageName,
                decision,
                trustedNow,
                zone,
            )?.let { boundaryAt ->
                restrictionBoundaryMessage(reasonKey, boundaryAt, zone)
            }
        }
        val fallbackMessage = if (boundaryMessage == null) reasonMessage(reason) else null
        if (secureLockActive()) {
            clearBlocker()
            return
        }
        overlay.show(
            packageName,
            label,
            fallbackMessage ?: reasonMessage(reason),
            boundaryMessage,
            app.allow_access_requests && accessState.second?.requests_allowed == true,
            accessState.second?.request,
        )
    }

    private suspend fun clearBlocker() {
        overlay.hide()
        shownPackage = null
        shownReason = null
    }

    private suspend fun stopCounting() {
        flushQuota(resume = false)
        quota.discard()
    }

    private suspend fun pauseAppBlocking() {
        flushQuota(resume = false)
        quota.discard()
        appBlockForegroundPackage = null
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

    private fun reasonMessage(reason: String): String = when (reason) {
        "temporarily_blocked" -> context.getString(R.string.app_block_reason_temporarily_blocked)
        "always_blocked" -> context.getString(R.string.app_block_reason_always_blocked)
        "curfew" -> context.getString(R.string.app_block_reason_curfew)
        "daily_limit" -> context.getString(R.string.app_block_reason_daily_limit)
        "weekly_limit" -> context.getString(R.string.app_block_reason_weekly_limit)
        "blocked_conservative" -> context.getString(R.string.app_block_reason_conservative)
        else -> context.getString(R.string.app_block_message)
    }

    private fun restrictionBoundaryMessage(reason: String, boundaryAt: Instant, zone: ZoneId): String =
        when (reason) {
            "temporarily_blocked" -> context.getString(
                R.string.app_block_boundary_temporarily_blocked,
                availabilityFormatter.format(boundaryAt.atZone(zone)),
            )
            "curfew" -> context.getString(
                R.string.app_block_boundary_curfew,
                availabilityFormatter.format(boundaryAt.atZone(zone)),
            )
            "daily_limit" -> context.getString(
                R.string.app_block_boundary_daily_limit,
                availabilityFormatter.format(boundaryAt.atZone(zone)),
            )
            "weekly_limit" -> context.getString(
                R.string.app_block_boundary_weekly_limit,
                availabilityFormatter.format(boundaryAt.atZone(zone)),
            )
            else -> context.getString(R.string.app_block_message)
        }

    private fun resolveAppLabel(packageName: String): String = runCatching {
        context.packageManager.getApplicationLabel(
            context.packageManager.getApplicationInfo(packageName, 0),
        ).toString()
    }.getOrDefault(packageName)

    private suspend fun flushQuotaIfDue() {
        if (quotaCounting() && SystemClock.elapsedRealtime() - sessionBoundaryElapsed >= QUOTA_FLUSH_INTERVAL_MS) {
            flushQuota(resume = true)
        }
    }

    private fun quotaCounting(): Boolean {
        val now = quota.monotonicNow
        val boundary = sessionBoundaryElapsed
        return quota.counting && boundary > 0L && now - boundary >= 0L
    }

    /**
     * Checkpoints the running quota interval: closes it into the pending state
     * and attempts persistence. [resume] re-opens a fresh interval for
     * continued counting (periodic flush); callers that are about to discard
     * or change package pass false.
     */
    private suspend fun flushQuota(resume: Boolean = true) {
        if (!quotaCounting()) return
        val runningZone = quota.currentZone()
        val runningPackage = quota.foregroundPackage
        quota.close()
        val stillPending = quota.partialFlush { charges ->
            quotaStore.addAll(charges)
        }
        if (stillPending.isNotEmpty()) {
            Log.w("AppBlockMonitor", "App quota persistence failed for ${stillPending.size} charge(s)")
        }
        if (resume && runningPackage != null) {
            sessionStartedAt = trustedNow().asInstantOrNull() ?: bestEffortNow()
            quota.begin(runningPackage, sessionStartedAt!!, runningZone)
            sessionBoundaryElapsed = SystemClock.elapsedRealtime()
        } else {
            sessionStartedAt = null
        }
    }

    private suspend fun usageWithPending(zone: ZoneId): AppBlockUsage? {
        val foreground = quota.foregroundPackage ?: return null
        val persisted = quotaStore.usage(foreground, bestEffortNow(), zone)
        // Pending charges are conservatively applied to both the daily and the
        // weekly bucket regardless of which school-timezone day they fall on.
        // This can over-attribute a midnight-crossing charge to the current
        // bucket, which is fail-closed (never grants free usage). A successful
        // flush persists them into the exact buckets they belong to.
        val pendingForPackage = quota.pendingCharges(foreground)
        val pendingMs = pendingForPackage.sumOf { it.durationMs }
        return AppBlockUsage(
            dailyMs = persisted.dailyMs + pendingMs,
            weeklyMs = persisted.weeklyMs + pendingMs,
        )
    }
}
