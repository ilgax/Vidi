package com.vidi.android.worker

import android.content.Context
import androidx.work.CoroutineWorker
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.local.dataStore
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.util.DeviceInfo
import kotlinx.coroutines.flow.first
import android.util.Log

class HeartbeatWorker(
    private val context: Context,
    workerParams: WorkerParameters
) : CoroutineWorker(context, workerParams) {

    override suspend fun doWork(): Result {
        val deviceStore = DeviceStore(context)
        val deviceId = deviceStore.deviceIdFlow.first()
        
        if (deviceId.isNullOrEmpty()) {
            Log.w("HeartbeatWorker", "No device ID, skipping checkin")
            return Result.failure()
        }

        return try {
            val body = CheckinRequestBody(
                os_version = DeviceInfo.osVersion,
                model = DeviceInfo.model,
                name = DeviceInfo.deviceName
            )
            val response = ApiClient.api.checkin(body)
            if (response.isSuccessful) {
                val status = response.body()?.data?.status
                if (status != null) {
                    deviceStore.saveStatus(status)
                }
                Result.success()
            } else if (response.code() == 404) {
                // Device removed server-side
                deviceStore.clear()
                Result.failure()
            } else {
                Result.retry()
            }
        } catch (e: Exception) {
            Log.e("HeartbeatWorker", "Checkin failed", e)
            Result.retry()
        }
    }
}
