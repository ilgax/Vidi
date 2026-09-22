package com.vidi.android.data.api

import retrofit2.Response
import retrofit2.http.Body
import retrofit2.http.GET
import retrofit2.http.POST
import kotlinx.serialization.Serializable

@Serializable
data class DevModeRequest(val dev_mode: Boolean, val proof: String? = null)

@Serializable
data class DevPortalPassphraseRequest(val passphrase: String)

@Serializable
data class DevPortalPassphraseResponse(
    val authorized: Boolean,
    val challenge: String,
    val expires_in_seconds: Int,
)

@Serializable
data class DevPortalAuthRequest(val challenge: String, val pattern: String)

@Serializable
data class DevPortalAuthResponse(
    val authorized: Boolean,
    val proof: String,
    val expires_in_seconds: Int,
)

interface VidiApi {
    @POST("/api/mdm/app-access")
    suspend fun requestAppAccess(@Body body: AppAccessSubmission): Response<DataResponse<AppAccessRequest>>

    @GET("/api/mdm/app-access")
    suspend fun appAccessState(@retrofit2.http.Query("package") packageName: String): Response<DataResponse<AppAccessState>>

    @POST("/api/mdm/enroll")
    suspend fun enroll(@Body body: EnrollRequestBody): Response<DataResponse<DeviceRead>>

    @POST("/api/mdm/checkin")
    suspend fun checkin(@Body body: CheckinRequestBody): Response<DataResponse<CheckinResponseData>>

    @POST("/api/mdm/checkin/vpn-recovery")
    suspend fun reportVpnRecovery(@Body body: VpnRecoveryReport): Response<DataResponse<String>>

    @POST("/api/mdm/checkin/dns-retry")
    suspend fun reportDnsRetry(@Body body: DnsRetryReport): Response<DataResponse<String>>

    @POST("/api/mdm/checkin/screen-time")
    suspend fun submitScreenTime(@Body body: ScreenTimeCheckinBody): Response<ScreenTimeRequest>

    @POST("/api/mdm/checkin/media-activity")
    suspend fun submitMediaActivities(
        // Explicit enrollment token for the batch. The auth interceptor never
        // overwrites this header, so a captured batch cannot be re-authenticated
        // under a later enrollment.
        @retrofit2.http.Header("X-Device-ID") deviceToken: String,
        // Server-verifiable enrollment instance. Core rejects the batch when
        // this no longer matches the device row (reactivation rotated it).
        @retrofit2.http.Header("X-Vidi-Enrollment-Generation") enrollmentGeneration: String,
        @Body body: MediaActivityCheckinBody,
    ): Response<DataResponse<MediaActivityIngestResult>>

    @retrofit2.http.PUT("/api/mdm/checkin/media-assets/{sha256}")
    suspend fun submitMediaAsset(
        @retrofit2.http.Path("sha256") sha256: String,
        @retrofit2.http.Header("X-Device-ID") deviceToken: String,
        @retrofit2.http.Header("X-Vidi-Enrollment-Generation") enrollmentGeneration: String,
        @Body body: okhttp3.RequestBody,
    ): Response<Unit>

    @POST("/api/mdm/checkin/devmode")
    suspend fun setDevMode(@Body body: DevModeRequest): Response<Unit>

    @POST("/api/mdm/devportal/passphrase")
    suspend fun verifyDevPortalPassphrase(
        @Body body: DevPortalPassphraseRequest,
    ): Response<DataResponse<DevPortalPassphraseResponse>>

    @POST("/api/mdm/devportal/auth")
    suspend fun devPortalAuth(@Body body: DevPortalAuthRequest): Response<DataResponse<DevPortalAuthResponse>>

    @POST("/api/mdm/integrity/challenge")
    suspend fun getIntegrityChallenge(): Response<DataResponse<IntegrityChallengeResponse>>

    @POST("/api/mdm/integrity/verify")
    suspend fun submitIntegrityVerification(
        @Body body: IntegrityVerifyRequest,
    ): Response<DataResponse<IntegrityVerifyResponseData>>

    @GET("/api/device/update-policy")
    suspend fun getUpdatePolicy(): Response<DataResponse<UpdatePolicyBody>>
}
