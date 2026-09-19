package com.vidi.android.worker

import android.content.Context
import android.util.Log
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.MediaActivityCheckinBody
import com.vidi.android.data.api.MediaActivityIngestResult
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.flow.first

/**
 * Uploads finalized logical media activities in bounded batches, acknowledging
 * individual intervals. Client ids are stable, so retries and duplicate batches
 * are idempotent server-side and no unsent interval is ever discarded by the
 * client.
 */
class MediaActivityUploadWorker(
    context: Context,
    workerParams: WorkerParameters,
) : CoroutineWorker(context, workerParams) {

    override suspend fun doWork(): Result {
        val deviceStore = DeviceStore(applicationContext)
        val deviceId = deviceStore.deviceIdFlow.first()
        if (deviceId.isNullOrEmpty()) return Result.success()
        ApiClient.updateDeviceId(deviceId)

        val runtime = MediaActivityRuntime.get(applicationContext)
        val pending = runtime.pendingUploads(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE)
        if (pending.isEmpty()) return Result.success()
        val chunks = MediaActivityPayloadPolicy.fit(pending)
        if (chunks.isEmpty()) return Result.success()
        Log.d(
            "MediaActivity",
            "batch queued activities=${chunks.size} intervals=${chunks.sumOf { it.intervals.size }}",
        )

        val response = try {
            ApiClient.api.submitMediaActivities(
                MediaActivityCheckinBody(
                    activities = chunks.map { it.activity.toWireBody(it.intervals) },
                ),
            )
        } catch (exception: Exception) {
            Log.w("MediaActivity", "batch upload failed", exception)
            return Result.retry()
        }

        return when {
            response.isSuccessful -> {
                val result = response.body()?.data ?: MediaActivityIngestResult()
                runtime.markUploaded(result.committed_interval_ids)
                runtime.removeIntervals(result.rejected_interval_ids)
                runtime.removeActivities(result.rejected_activity_ids)
                Log.d(
                    "MediaActivity",
                    "batch uploaded committed=${result.committed_interval_ids.size} rejected_intervals=${result.rejected_interval_ids.size} rejected_activities=${result.rejected_activity_ids.size}",
                )
                if (runtime.hasPendingUploads()) {
                    MediaActivityUploadScheduler.enqueue(
                        applicationContext,
                        delayMs = 0L,
                        policy = ExistingWorkPolicy.APPEND_OR_REPLACE,
                    )
                }
                Result.success()
            }

            response.code() == 400 || response.code() == 413 || response.code() == 422 -> {
                // A permanently malformed batch must not block later activity.
                // Per-item rejections arrive as HTTP 200 with rejected ids.
                Log.w(
                    "MediaActivity",
                    "batch dropped status=${response.code()} activities=${chunks.size}",
                )
                runtime.removeActivities(chunks.map { it.activity.client_activity_id })
                Result.success()
            }

            else -> {
                Log.w("MediaActivity", "batch upload retry status=${response.code()}")
                Result.retry()
            }
        }
    }
}