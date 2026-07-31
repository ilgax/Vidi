package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import androidx.work.CoroutineWorker
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.util.DeviceInfo
import kotlinx.coroutines.flow.first
import android.util.Log
import androidx.work.*

class HeartbeatWorker(
    private val context: Context,
    workerParams: WorkerParameters
) : CoroutineWorker(context, workerParams) {

    companion object {
        const val PERIODIC_WORK_NAME = "heartbeat_worker"
        const val MANUAL_WORK_NAME = "manual_checkin"

        fun triggerNow(context: Context) {
            val request = OneTimeWorkRequestBuilder<HeartbeatWorker>()
                .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST)
                .build()
            WorkManager.getInstance(context).enqueueUniqueWork(
                MANUAL_WORK_NAME,
                ExistingWorkPolicy.REPLACE,
                request
            )
        }
    }

    override suspend fun doWork(): Result {
        val deviceStore = DeviceStore(context)
        val deviceId = deviceStore.deviceIdFlow.first()
        
        if (deviceId.isNullOrEmpty()) {
            Log.w("HeartbeatWorker", "No device ID, skipping checkin")
            return Result.failure()
        }
        ApiClient.updateDeviceId(deviceId)

        return try {
            val pushToken = deviceStore.pushTokenFlow.first()
            val body = CheckinRequestBody(
                os_version = DeviceInfo.osVersion,
                model = DeviceInfo.model,
                name = DeviceInfo.deviceName,
                push_token = pushToken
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
                MonitoringShutdown(
                    clearIdentity = { deviceStore.clear() },
                    cancelHeartbeatWork = {
                        WorkManager.getInstance(context).cancelUniqueWork(PERIODIC_WORK_NAME)
                        WorkManager.getInstance(context).cancelUniqueWork(MANUAL_WORK_NAME)
                    },
                    stopVpn = {
                        context.stopService(Intent(context, VidiVpnService::class.java))
                    }
                ).run()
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
