package com.vidi.android.data.api

import kotlinx.serialization.Serializable

@Serializable
data class EnrollRequestBody(
    val token: String,
    val udid: String,
    val platform: String = "android",
    val name: String? = null,
    val model: String? = null,
    val os_version: String? = null,
    val push_token: String? = null
)

@Serializable
data class CheckinRequestBody(
    val os_version: String? = null,
    val model: String? = null,
    val name: String? = null,
    val push_token: String? = null,
    val protection_health: ProtectionHealthBody? = null,
    val android_user_state: String? = null,
    val user_switch_events: List<UserSwitchEvent>? = null,
    val user_switch_dropped_count: Long? = null,
    val app_block_attempts: List<AppBlockAttempt> = emptyList(),
    val local_lock_overrides: List<LocalLockOverrideEvent> = emptyList(),
)

@Serializable
data class ProtectionHealthBody(
    val vpn: String,
    val device_admin: String,
    val notifications: String,
    val full_screen_intent: String,
    val private_dns: String,
    val usage_access: String = "unknown",
    val overlay_permission: String = "unknown",
    // Android DNS protection mode: "monitored" (Vidi DoH) or "degraded"
    // (emergency underlying-network fallback). Old clients omit the field;
    // "monitored" is the safe default.
    val dns_protection: String = DnsProtectionStates.MONITORED,
    // Coarse operational diagnostics emitted only while DNS protection is
    // degraded/recovering. These fields never contain domains or query data.
    val dns_protection_degraded_reason: String? = null,
    val dns_protection_degraded_duration_ms: Long? = null,
    // Android NotificationListenerService access. This is distinct from the
    // POST_NOTIFICATIONS runtime permission above: it controls whether Vidi
    // can dismiss notifications posted by blocked apps.
    val notification_access: String = "unknown",
    val android_profile_count: Int? = null,
    val vpn_recovery: com.vidi.android.worker.VpnRecoveryHealth? = null,
    val accessibility: String = "not_setup",
    val secure_lock: com.vidi.android.worker.SecureLockHealth? = null,
)

object DnsProtectionStates {
    const val MONITORED = "monitored"
    const val DEGRADED = "degraded"
}

@Serializable
data class DataResponse<T>(
    val data: T?,
    val error: String? = null
)

@Serializable
data class DeviceRead(
    val id: String,
    val student_id: String,
    val udid: String,
    val platform: String,
    // Server-generated Media Activity enrollment instance. Null on older
    // servers; media activity stays disabled until an authenticated heartbeat
    // provides it.
    val enrollment_generation: String? = null,
    val enrollment_status: String = "enrolled",
    // Deprecated compatibility alias. The server defines this as enrollment
    // only; it never carries DNS silence or VPN risk.
    val status: String = "enrolled",
)

@Serializable
data class CheckinResponseData(
    // Deprecated compatibility alias. This is enrollment-only, not a health
    // or risk state.
    val status: String = "enrolled",
    val enrollment_status: String = "enrolled",
    val management_status: String = "unknown",
    val dns_status: String = "unknown",
    val vpn_suspected: Boolean = false,
    val lock: DesiredLockState? = null,
    val local_lock_authorization: LocalLockAuthorization? = null,
    val local_lock_override_ack: List<String> = emptyList(),
    val screen_time_request: ScreenTimeRequest? = null,
    val vpn_recovery_request: VpnRecoveryRequest? = null,
    val dns_retry_request: DnsRetryRequest? = null,
    val user_switch_ack: UserSwitchAck? = null,
    val app_block_policy: AppBlockPolicy? = null,
    val app_block_attempt_ack: AppBlockAttemptAck? = null,
    val app_access_decisions: List<AppAccessRequest> = emptyList(),
    val dev_portal_blocked: Boolean = false,
    val server_time: String? = null,
    // Server enrollment generation learned from the authenticated heartbeat
    // for devices enrolled before this field existed.
    val media_enrollment_generation: String? = null,
    // Absent from older servers and on a failed server read; the device then
    // keeps the branding it last applied.
    val branding: TeacherBranding? = null,
)

/** Images the device's teacher chose to replace the app's bundled artwork. */
@Serializable
data class TeacherBranding(
    val home_image_url: String? = null,
    // Already applied by the server to locks without their own image; carried
    // here so the device can cache it before a lock arrives.
    val lock_image_url: String? = null,
    val app_block_image_url: String? = null,
    // Key of a launcher icon bundled in the app; null or unknown keeps the
    // Vidi icon.
    val launcher_icon: String? = null,
)

@Serializable
data class VpnRecoveryRequest(val id: String, val expires_at: String)

@Serializable
data class VpnRecoveryReport(
    val request_id: String,
    val status: String,
    val tunnel_active: Boolean = false,
)

@Serializable
data class DnsRetryRequest(val id: String, val expires_at: String)

@Serializable
data class DnsRetryReport(
    val request_id: String,
    val status: String,
)

@Serializable
data class AppBlockAttempt(
    val client_event_id: String,
    val package_name: String,
    val app_label: String? = null,
    val attempted_at: String,
    val reason: String,
)

@Serializable
data class AppBlockAttemptAck(
    val committed_event_ids: List<String> = emptyList(),
    val rejected_event_ids: List<String> = emptyList(),
)

@Serializable
data class AppBlockCurfew(
    val start: String,
    val end: String,
    val days: List<Int> = emptyList(),
)

@Serializable
data class AppBlockAppPolicy(
    val allow_access_requests: Boolean = false,
    val package_name: String,
    val app_label: String? = null,
    val always_block: Boolean = false,
    val temporary_block_until: String? = null,
    val daily_allowance_ms: Long? = null,
    val weekly_allowance_ms: Long? = null,
    val curfew: AppBlockCurfew? = null,
)

@Serializable
data class AppBlockPolicy(
    val revision: Long = 0L,
    val school_timezone: String = "UTC",
    val apps: List<AppBlockAppPolicy> = emptyList(),
)

@Serializable
data class UserSwitchEvent(
    val client_event_id: String,
    val background_at: String,
    val returned_at: String? = null,
    val duration_ms: Long? = null,
    val source: String,
)

@Serializable
data class UserSwitchAck(
    val committed_event_ids: List<String>,
    val accepted_dropped_count: Long,
)

@Serializable
data class ScreenTimeRequest(
    val id: String,
    val range_start: String,
    val range_end: String,
    val expires_at: String,
)

@Serializable
data class ScreenTimeEntryBody(
    val package_name: String,
    val app_label: String? = null,
    val foreground_ms: Long,
    val app_category: Int? = null,
)

@Serializable
data class ScreenTimeCheckinBody(
    val status: String,
    val request_id: String,
    val captured_at: String? = null,
    val device_timezone: String? = null,
    val failure_code: String? = null,
    val apps: List<ScreenTimeEntryBody> = emptyList(),
)

@Serializable
data class DesiredLockState(
    val revision: Long = 0,
    val locked_until: String? = null,
    val message: String? = null,
    val image_url: String? = null,
)

@Serializable
data class IntegrityChallengeResponse(
    val challenge: String,
    val expires_in_seconds: Int = 0,
    // Core derives this canonical UUID exclusively from the signed
    // X-Device-ID credential that authenticated this request. It is used only
    // for Play Integrity requestHash binding, never as an auth credential.
    val device_id: String,
)

@Serializable
data class IntegrityVerifyRequest(
    val challenge: String,
    val integrity_token: String,
)

@Serializable
data class IntegrityVerifyResponseData(
    val state: String,
)

@Serializable
data class UpdatePolicyBody(
    val latest_version_code: Long? = null,
    val minimum_version_code: Long? = null,
)

@Serializable
data class AppSnapshotEntryBody(
    val package_name: String,
    val label: String? = null,
    val first_install_time_ms: Long? = null,
)

@Serializable
data class AppSnapshotBody(
    val apps: List<AppSnapshotEntryBody>,
)
