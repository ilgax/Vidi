package com.vidi.android.data.api

import retrofit2.Response
import retrofit2.http.Body
import retrofit2.http.POST

interface VidiApi {
    @POST("/api/mdm/enroll")
    suspend fun enroll(@Body body: EnrollRequestBody): Response<DataResponse<DeviceRead>>

    @POST("/api/mdm/checkin")
    suspend fun checkin(@Body body: CheckinRequestBody): Response<DataResponse<CheckinResponseData>>
}
