package com.vidi.android.worker

import kotlinx.serialization.Serializable

/** Shared, persisted policy. A successful establishment only resets establishment backoff. */
internal object VpnResiliencePolicy {
    const val VERSION = 2
    const val HISTORY_LIMIT = 32
    const val OBSERVATION_TTL_MS = 5 * 60_000L
    const val INTERRUPTION_WINDOW_MS = 10 * 60_000L
    const val INTERRUPTION_THRESHOLD = 3
    const val STABLE_INTERVAL_MS = 10 * 60_000L
    const val LOSS_GRACE_MS = 60_000L

    fun permittedOpportunity(reason: String): Boolean = reason in setOf("app_foreground", "boot_unlock_or_update", "teacher_fcm_window")

    fun interruptionRetryDelay(losses: Int): Long = VpnRecoveryCoordinator.DEFAULT_BACKOFF_DELAYS_MS[
        (losses - INTERRUPTION_THRESHOLD).coerceIn(0, VpnRecoveryCoordinator.DEFAULT_BACKOFF_DELAYS_MS.lastIndex)
    ]

    fun canObserveConflict(active: Boolean, outageAt: Long?, now: Long): Boolean =
        !active && outageAt != null && now - outageAt >= 5_000

    fun alwaysOnState(supported: Boolean, available: Boolean, value: Boolean?, verifiedAt: Long?, now: Long): String = when {
        !supported -> "unsupported"
        !available || value == null || verifiedAt == null || now < verifiedAt || now - verifiedAt > OBSERVATION_TTL_MS -> "not_currently_verified"
        value -> "enabled"
        else -> "disabled"
    }

    fun stopOutcome(enrolled: Boolean, expected: Boolean, active: Boolean): String? = when {
        !enrolled -> "unenrolled"
        !expected -> "monitoring_not_expected"
        active -> "already_running"
        else -> null
    }

    fun classifyStartFailure(exception: RuntimeException): String = when {
        exception.javaClass.simpleName == "ForegroundServiceStartNotAllowedException" ||
            exception is IllegalStateException -> "background_start_restricted"
        else -> "failed"
    }
}

@Serializable
data class VpnInterruption(
    val at_ms: Long,
    val reason: String,
    val result: String? = null,
    val duration_ms: Long? = null,
)

@Serializable
data class VpnRecoveryEvent(
    val at_ms: Long,
    val reason: String,
    val service_present: Boolean,
    val tunnel_active: Boolean,
    val monitoring_expected: Boolean,
    val consent: String,
    val always_on: Boolean?,
    val result: String,
    val retry_after_ms: Long = 0,
)

@Serializable
data class VpnRecoveryHealth(
    val capability_version: Int = VpnResiliencePolicy.VERSION,
    val app_version: String = "",
    val version_code: Int = 0,
    val build_id: String = "",
    val api_level: Int = 0,
    val service_present: Boolean = false,
    val tunnel_active: Boolean = false,
    val monitoring_expected: Boolean = false,
    val consent: String = "unknown",
    val always_on_state: String = "not_currently_verified",
    val observation_available: Boolean = false,
    val always_on_last_verified: Boolean? = null,
    val lockdown_last_verified: Boolean? = null,
    val verified_at_ms: Long? = null,
    val observed_at_ms: Long = 0,
    val last_established_at_ms: Long? = null,
    val last_result: String? = null,
    val outage_since_ms: Long? = null,
    val healthy_since_ms: Long? = null,
    val repeated_interruptions: Boolean = false,
    val possible_vpn_conflict: Boolean = false,
    val retry_at_ms: Long = 0,
    val background_restricted: Boolean = false,
    val recovery_notifications_enabled: Boolean = false,
    val interruptions: List<VpnInterruption> = emptyList(),
    val history: List<VpnRecoveryEvent> = emptyList(),
) {
    fun serviceLost(now: Long): VpnRecoveryHealth = if (healthy_since_ms != null || outage_since_ms != null) {
        interrupted(now, "service_lost")
    } else this // Initial setup and resumption after an authorized stop are not interruptions.

    fun interrupted(now: Long, reason: String, possibleConflict: Boolean = false): VpnRecoveryHealth {
        if (outage_since_ms != null) return copy(possible_vpn_conflict = possible_vpn_conflict || possibleConflict)
        val recent = (interruptions + VpnInterruption(now, reason)).takeLast(VpnResiliencePolicy.HISTORY_LIMIT)
        val losses = recent.count {
            it.at_ms in (now - VpnResiliencePolicy.INTERRUPTION_WINDOW_MS)..now
        }
        val repeated = repeated_interruptions || losses >= VpnResiliencePolicy.INTERRUPTION_THRESHOLD
        return copy(
            tunnel_active = false, healthy_since_ms = null, outage_since_ms = now,
            interruptions = recent, repeated_interruptions = repeated,
            possible_vpn_conflict = possible_vpn_conflict || possibleConflict,
            retry_at_ms = if (repeated) maxOf(retry_at_ms, now + VpnResiliencePolicy.interruptionRetryDelay(losses)) else retry_at_ms,
        )
    }

    fun established(now: Long): VpnRecoveryHealth = copy(
        tunnel_active = true, consent = "granted", outage_since_ms = null,
        healthy_since_ms = healthy_since_ms ?: now, last_established_at_ms = now,
        last_result = "recovered", retry_at_ms = 0, background_restricted = false,
        interruptions = interruptions.map {
            if (it.result == null) it.copy(result = "recovered", duration_ms = (now - it.at_ms).coerceAtLeast(0)) else it
        },
    )

    fun observedHealthy(now: Long): VpnRecoveryHealth = if (tunnel_active && healthy_since_ms != null &&
        now - healthy_since_ms >= VpnResiliencePolicy.STABLE_INTERVAL_MS
    ) copy(repeated_interruptions = false, possible_vpn_conflict = false, interruptions = emptyList()) else this

    fun append(event: VpnRecoveryEvent): VpnRecoveryHealth = copy(
        history = (history + event).takeLast(VpnResiliencePolicy.HISTORY_LIMIT), last_result = event.result,
    )
}
