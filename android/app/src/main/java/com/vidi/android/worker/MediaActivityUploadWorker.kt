package com.vidi.android.worker

import android.content.Context
import android.util.Log
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.MediaActivityCheckinBody
import com.vidi.android.data.api.MediaActivityIngestResult

/**
 * Uploads finalized logical media activities in bounded batches, acknowledging
 * individual intervals. Each request is explicitly authenticated with the
 * captured enrollment token and generation and is aborted if either changed
 * before sending, so retries are idempotent and no unsent interval is ever
 * discarded by the client.
 */
class MediaActivityUploadWorker(
    context: Context,
    workerParams: WorkerParameters,
) : CoroutineWorker(context, workerParams) {

    override suspend fun doWork(): Result {
        val runtime = MediaActivityRuntime.get(applicationContext)
        val batchLimit = inputData.getInt(
            MediaActivityUploadScheduler.KEY_BATCH_LIMIT,
            MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE,
        )
        val intervalLimit = inputData.getInt(
            MediaActivityUploadScheduler.KEY_INTERVAL_LIMIT,
            MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST,
        )
        val session = MediaActivityUploadSession(runtime)
        val prepared = session.prepare(batchLimit, intervalLimit) ?: return Result.success()
        val confirmed = session.confirm(prepared)
        if (confirmed == null) {
            // Enrollment changed (or ended) after the batch was captured. Local
            // state for the previous enrollment is gone; never send it under a
            // later enrollment.
            Log.w("MediaActivity", "enrollment changed before send; batch aborted without sending")
            return Result.success()
        }
        Log.d(
            "MediaActivity",
            "batch queued activities=${confirmed.chunks.size} intervals=${confirmed.chunks.sumOf { it.intervals.size }}",
        )

        val body = MediaActivityCheckinBody(
            activities = confirmed.chunks.map { it.activity.toWireBody(it.intervals) },
        )
        val response = try {
            ApiClient.api.submitMediaActivities(
                confirmed.enrollment.token,
                confirmed.enrollment.generation,
                body,
            )
        } catch (exception: Exception) {
            Log.w("MediaActivity", "batch upload failed", exception)
            return Result.retry()
        }

        return when (response.code()) {
            in 200..299 -> {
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
                        batchLimit = batchLimit,
                        intervalLimit = intervalLimit,
                    )
                }
                Result.success()
            }

            409 -> {
                // Core rotated the enrollment generation: this batch belongs to a
                // closed enrollment. Never retry it under the current identity.
                Log.w("MediaActivity", "enrollment generation closed; batch abandoned")
                Result.success()
            }

            400, 413, 422 -> {
                val intervalIds = confirmed.chunks.flatMap { chunk ->
                    chunk.intervals.map { it.client_interval_id }
                }
                when (
                    MediaActivityUploadFailurePolicy.decide(
                        response.code(),
                        runAttemptCount,
                        batchLimit,
                        intervalLimit,
                    )
                ) {
                    MediaActivityUploadFailureDecision.SPLIT_AND_RETRY -> {
                        val nextBatchLimit =
                            MediaActivityUploadFailurePolicy.halveBatchLimit(batchLimit)
                        val nextIntervalLimit =
                            MediaActivityUploadFailurePolicy.halveIntervalLimit(intervalLimit)
                        Log.w(
                            "MediaActivity",
                            "batch rejected status=${response.code()}; isolating smaller batch=$nextBatchLimit intervals=$nextIntervalLimit",
                        )
                        MediaActivityUploadScheduler.enqueue(
                            applicationContext,
                            delayMs = 0L,
                            policy = ExistingWorkPolicy.APPEND_OR_REPLACE,
                            batchLimit = nextBatchLimit,
                            intervalLimit = nextIntervalLimit,
                        )
                        Result.success()
                    }

                    MediaActivityUploadFailureDecision.QUARANTINE_AND_CONTINUE -> {
                        // Minimum unit still fails: quarantine only these
                        // intervals, never the merge identity, and let later
                        // playback on the same package/title upload normally.
                        Log.w(
                            "MediaActivity",
                            "batch quarantined status=${response.code()} intervals=${intervalIds.size}",
                        )
                        runtime.quarantineIntervals(intervalIds)
                        if (runtime.hasPendingUploads()) {
                            MediaActivityUploadScheduler.enqueue(
                                applicationContext,
                                delayMs = 0L,
                                policy = ExistingWorkPolicy.APPEND_OR_REPLACE,
                                batchLimit = batchLimit,
                                intervalLimit = intervalLimit,
                            )
                        }
                        Result.success()
                    }

                    MediaActivityUploadFailureDecision.RETRY -> {
                        Log.w(
                            "MediaActivity",
                            "batch upload retry status=${response.code()} attempt=$runAttemptCount",
                        )
                        Result.retry()
                    }
                }
            }

            else -> {
                Log.w("MediaActivity", "batch upload retry status=${response.code()}")
                Result.retry()
            }
        }
    }
}