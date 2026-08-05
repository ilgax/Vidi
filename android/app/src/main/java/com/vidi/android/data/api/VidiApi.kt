package com.vidi.android.data.api

import retrofit2.Response
import retrofit2.http.Body
import retrofit2.http.POST
import kotlinx.serialization.Serializable

@Serializable
data class DevModeRequest(val dev_mode: Boolean, val proof: String? = null)

@Serializable
data class DevPortalAuthRequest(val passphrase: String, val pattern: String)

@Serializable
data class DevPortalAuthResponse(
    val authorized: Boolean,
    val proof: String,
    val expires_in_seconds: Int,
)

interface VidiApi {
    @POST("/api/mdm/enroll")
    suspend fun enroll(@Body body: EnrollRequestBody): Response<DataResponse<DeviceRead>>

    @POST("/api/mdm/checkin")
    suspend fun checkin(@Body body: CheckinRequestBody): Response<DataResponse<CheckinResponseData>>

    @POST("/api/mdm/checkin/screen-time")
    suspend fun submitScreenTime(@Body body: ScreenTimeCheckinBody): Response<ScreenTimeRequest>

    @POST("/api/mdm/checkin/devmode")
    suspend fun setDevMode(@Body body: DevModeRequest): Response<Unit>

    @POST("/api/mdm/devportal/auth")
    suspend fun devPortalAuth(@Body body: DevPortalAuthRequest): Response<DataResponse<DevPortalAuthResponse>>
}
