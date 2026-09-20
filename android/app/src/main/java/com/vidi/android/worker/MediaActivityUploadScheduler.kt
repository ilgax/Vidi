package com.vidi.android.worker

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.Data
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import java.util.concurrent.TimeUnit

object MediaActivityUploadScheduler {
    const val UNIQUE_WORK = "media_activity_upload"
    const val KEY_BATCH_LIMIT = "media_activity_batch_limit"
    const val KEY_INTERVAL_LIMIT = "media_activity_interval_limit"

    fun enqueue(
        context: Context,
        delayMs: Long = MEDIA_ACTIVITY_UPLOAD_DEBOUNCE_MS,
        policy: ExistingWorkPolicy = ExistingWorkPolicy.KEEP,
        batchLimit: Int = MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE,
        intervalLimit: Int = MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST,
    ) {
        val request = OneTimeWorkRequestBuilder<MediaActivityUploadWorker>()
            .setConstraints(
                Constraints.Builder()
                    .setRequiredNetworkType(NetworkType.CONNECTED)
                    .build(),
            )
            .setInitialDelay(delayMs, TimeUnit.MILLISECONDS)
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
            .setInputData(
                Data.Builder()
                    .putInt(KEY_BATCH_LIMIT, batchLimit)
                    .putInt(KEY_INTERVAL_LIMIT, intervalLimit)
                    .build(),
            )
            .build()
        WorkManager.getInstance(context.applicationContext).enqueueUniqueWork(
            UNIQUE_WORK,
            policy,
            request,
        )
    }
}