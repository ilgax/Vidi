package com.vidi.android.worker

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody.Companion.toRequestBody
import java.util.concurrent.TimeUnit

/** Independent retries: an image request can never fail the activity worker. */
class MediaAssetUploadWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result {
        val session = MediaAssetUploadSession(MediaActivityRuntime.get(applicationContext)) { identity, hash, asset ->
            ApiClient.api.submitMediaAsset(
                hash, identity.token, identity.generation,
                asset.bytes.toRequestBody(asset.mime.toMediaType()),
            ).code()
        }
        return if (session.upload()) Result.retry() else Result.success()
    }

    companion object {
        fun enqueue(context: Context) {
            // Optional artwork scheduling must never fail collector startup or
            // the ordinary activity upload that called us.
            runCatching { enqueueSafely(context) }
        }

        private fun enqueueSafely(context: Context) {
            val request = OneTimeWorkRequestBuilder<MediaAssetUploadWorker>()
                .setConstraints(
                    Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build(),
                )
                .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 30, TimeUnit.SECONDS)
                .build()
            WorkManager.getInstance(context).enqueueUniqueWork(
                "media_asset_upload", ExistingWorkPolicy.APPEND_OR_REPLACE, request,
            )
        }
    }
}
