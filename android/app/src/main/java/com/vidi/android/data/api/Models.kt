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
    val push_token: String? = null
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
    val status: String
)
