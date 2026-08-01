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
)

@Serializable
data class ProtectionHealthBody(
    val vpn: String,
    val device_admin: String,
    val notifications: String,
    val full_screen_intent: String,
    val private_dns: String,
    val usage_access: String = "unknown",
)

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
    val status: String
)

@Serializable
data class CheckinResponseData(
    val status: String,
    val lock: DesiredLockState? = null,
    val screen_time_request: ScreenTimeRequest? = null,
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
