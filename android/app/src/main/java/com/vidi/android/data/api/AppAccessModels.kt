package com.vidi.android.data.api

import kotlinx.serialization.Serializable

@Serializable
data class AppAccessSubmission(
    val package_name: String,
    val reason: String,
    val student_message: String = "",
    val requested_duration: String,
)

@Serializable
data class AppAccessGrant(
    val id: String,
    val student_id: String,
    val device_id: String,
    val package_name: String,
    val expires_at: String,
    val status: String,
)

@Serializable
data class AppAccessRequest(
    val id: String,
    val student_id: String,
    val device_id: String,
    val package_name: String,
    val app_label: String,
    val status: String,
    val requested_duration: String,
    val expires_at: String,
    val grant: AppAccessGrant? = null,
)

@Serializable
data class AppAccessState(
    val allowed: Boolean = false,
    val requests_allowed: Boolean = false,
    val student_id: String,
    val device_id: String,
    val server_time: String,
    val grant_id: String? = null,
    val package_name: String? = null,
    val expires_at: String? = null,
    val request: AppAccessRequest? = null,
)
