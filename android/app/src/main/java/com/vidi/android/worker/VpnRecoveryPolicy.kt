package com.vidi.android.worker

/**
 * The locally observable state used by automatic VPN recovery.
 *
 * This deliberately contains no DNS signal. A quiet DNS tunnel is still a
 * healthy tunnel; only the service/runtime state participates in recovery.
 */
internal data class VpnRecoverySnapshot(
    val enrolled: Boolean,
    val monitoringExpected: Boolean,
    val vpnConsentGranted: Boolean,
    val vpnActive: Boolean,
)

internal enum class VpnRecoveryAction {
    NONE,
    START_TUNNEL,
    SHOW_REPAIR,
}

/** Platform boundary of the shared coordinator, injectable for missing-service policy tests. */
internal fun dispatchMissingVpnServiceRecovery(
    coordinator: VpnRecoveryCoordinator,
    snapshot: VpnRecoverySnapshot,
    nowMs: Long,
    startService: () -> Unit,
    showConsentRepair: () -> Unit,
    onFailure: (String, Long) -> Unit,
): String {
    VpnResiliencePolicy.stopOutcome(snapshot.enrolled, snapshot.monitoringExpected, snapshot.vpnActive)?.let { return it }
    return when (coordinator.requestWatchdogRecovery(snapshot, nowMs)) {
        VpnRecoveryAction.NONE -> "recovering"
        VpnRecoveryAction.SHOW_REPAIR -> { showConsentRepair(); "consent_required" }
        VpnRecoveryAction.START_TUNNEL -> try {
            startService()
            "service_start_requested"
        } catch (exception: RuntimeException) {
            val result = VpnResiliencePolicy.classifyStartFailure(exception)
            onFailure(result, coordinator.recordFailure(nowMs))
            result
        }
    }
}

/**
 * Serializes automatic recovery requests and applies bounded retry backoff.
 * Android lifecycle and notification calls live outside this class so the
 * safety policy can be tested on the JVM.
 */
internal class VpnRecoveryCoordinator(
    private val attemptLeaseMs: Long = DEFAULT_ATTEMPT_LEASE_MS,
    private val backoffDelaysMs: List<Long> = DEFAULT_BACKOFF_DELAYS_MS,
) {
    companion object {
        const val IMMEDIATE_RECOVERY_DELAY_MS = 2_000L
        const val DEFAULT_ATTEMPT_LEASE_MS = 10_000L
        val DEFAULT_BACKOFF_DELAYS_MS = listOf(2_000L, 5_000L, 15_000L, 30_000L, 60_000L)
    }

    private var failureCount = 0
    private var nextAttemptAtMs = 0L
    private var attemptLeaseUntilMs = 0L
    private var promptRecoveryPending = false
    private var promptRecoveryAttempted = false
    private var repairNotificationShown = false

    /** Returns true only for the first prompt recovery scheduled for an outage. */
    @Synchronized
    fun schedulePromptRecovery(): Boolean {
        if (promptRecoveryPending || promptRecoveryAttempted) return false
        promptRecoveryPending = true
        return true
    }

    /**
     * Resolves the one delayed prompt recovery attempt. Watchdog requests are
     * suppressed while that prompt is pending so the delay remains meaningful.
     */
    @Synchronized
    fun requestPromptRecovery(snapshot: VpnRecoverySnapshot, nowMs: Long): VpnRecoveryAction {
        promptRecoveryPending = false
        promptRecoveryAttempted = true
        return requestStart(snapshot, nowMs)
    }

    /** Resolves a periodic watchdog recovery request. */
    @Synchronized
    fun requestWatchdogRecovery(snapshot: VpnRecoverySnapshot, nowMs: Long): VpnRecoveryAction {
        if (promptRecoveryPending) return VpnRecoveryAction.NONE
        return requestStart(snapshot, nowMs)
    }

    /** Records a failed service/tunnel establishment and advances backoff. */
    @Synchronized
    fun recordFailure(nowMs: Long): Long {
        attemptLeaseUntilMs = 0L
        val delay = backoffDelaysMs.getOrElse(failureCount) { backoffDelaysMs.lastOrNull() ?: 0L }
        failureCount += 1
        nextAttemptAtMs = nowMs + delay
        return delay
    }

    /** A real established tunnel clears all retry and notification suppression state. */
    @Synchronized
    fun recordSuccessfulEstablishment() {
        failureCount = 0
        nextAttemptAtMs = 0L
        attemptLeaseUntilMs = 0L
        promptRecoveryPending = false
        promptRecoveryAttempted = false
        repairNotificationShown = false
    }

    /** Clears automatic state when Vidi explicitly stops monitoring. */
    @Synchronized
    fun cancelAutomaticRecovery() {
        failureCount = 0
        nextAttemptAtMs = 0L
        attemptLeaseUntilMs = 0L
        promptRecoveryPending = false
        promptRecoveryAttempted = false
        repairNotificationShown = false
    }

    /** Releases a prompt held by a service instance that is being recreated. */
    @Synchronized
    fun abandonPromptRecovery() {
        promptRecoveryPending = false
    }

    @Synchronized
    fun remainingDelayMs(nowMs: Long): Long =
        (maxOf(nextAttemptAtMs, attemptLeaseUntilMs) - nowMs).coerceAtLeast(IMMEDIATE_RECOVERY_DELAY_MS)

    /**
     * Returns true once per degraded episode for transient failures. Consent
     * repair is deliberately re-presentable after the user dismisses it.
     * NotificationCompat's existing same-ID/only-alert-once behavior prevents
     * repeated alert sounds while the entry point remains visible.
     */
    @Synchronized
    fun shouldShowRepairNotification(consentRequired: Boolean = false): Boolean {
        if (consentRequired) return true
        if (repairNotificationShown) return false
        repairNotificationShown = true
        return true
    }

    private fun requestStart(
        snapshot: VpnRecoverySnapshot,
        nowMs: Long,
    ): VpnRecoveryAction {
        if (!snapshot.enrolled || !snapshot.monitoringExpected || snapshot.vpnActive) {
            return VpnRecoveryAction.NONE
        }
        if (!snapshot.vpnConsentGranted) return VpnRecoveryAction.SHOW_REPAIR
        if (nowMs < nextAttemptAtMs || nowMs < attemptLeaseUntilMs) {
            return VpnRecoveryAction.NONE
        }

        attemptLeaseUntilMs = nowMs + attemptLeaseMs
        return VpnRecoveryAction.START_TUNNEL
    }
}
