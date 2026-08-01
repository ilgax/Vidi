package com.vidi.android.worker

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.Constraints
import androidx.work.Data
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import com.vidi.android.data.api.ScreenTimeRequest
import com.vidi.android.data.local.DeviceStore
import java.time.Duration
import java.time.Instant
import java.time.OffsetDateTime
import java.util.UUID
import java.util.concurrent.TimeUnit

internal object ScreenTimeRequestParser {
    fun fromFirebase(data: Map<String, String>): ScreenTimeRequest? {
        if (data["action"] != "screen_time_request") return null
        return parse(
            id = data["request_id"],
            rangeStart = data["range_start"],
            rangeEnd = data["range_end"],
            expiresAt = data["expires_at"],
        )
    }

    fun fromHeartbeat(request: ScreenTimeRequest): ScreenTimeRequest? =
        parse(request.id, request.range_start, request.range_end, request.expires_at)

    fun validate(request: ScreenTimeRequest, now: Instant = Instant.now()): Boolean {
        val parsed = parse(
            request.id,
            request.range_start,
            request.range_end,
            request.expires_at,
        )
        return parsed != null && parseInstant(parsed.expires_at).isAfter(now)
    }

    private fun parse(
        id: String?,
        rangeStart: String?,
        rangeEnd: String?,
        expiresAt: String?,
    ): ScreenTimeRequest? {
        return try {
            val requestId = UUID.fromString(id).toString()
            val start = parseInstant(rangeStart)
            val end = parseInstant(rangeEnd)
            val expiry = parseInstant(expiresAt)
            if (!end.isAfter(start) || !expiry.isAfter(end)) {
                null
            } else {
                ScreenTimeRequest(
                    requestId,
                    requireNotNull(rangeStart),
                    requireNotNull(rangeEnd),
                    requireNotNull(expiresAt),
                )
            }
        } catch (_: RuntimeException) {
            null
        }
    }

    internal fun parseInstant(value: String?): Instant = try {
        Instant.parse(requireNotNull(value))
    } catch (_: RuntimeException) {
        OffsetDateTime.parse(requireNotNull(value)).toInstant()
    }
}

internal object ScreenTimeRequestScheduler {
    private const val WORK_PREFIX = "screen_time_request_"

    internal fun uniqueWorkName(requestId: String): String = WORK_PREFIX + requestId

    suspend fun enqueue(context: Context, request: ScreenTimeRequest) {
        if (!ScreenTimeRequestParser.validate(request)) return
        if (DeviceStore(context).hasCompletedScreenTimeRequest(request.id)) return
        val input = Data.Builder()
            .putString(ScreenTimeWorker.KEY_REQUEST_ID, request.id)
            .putString(ScreenTimeWorker.KEY_RANGE_START, request.range_start)
            .putString(ScreenTimeWorker.KEY_RANGE_END, request.range_end)
            .putString(ScreenTimeWorker.KEY_EXPIRES_AT, request.expires_at)
            .build()
        val work = OneTimeWorkRequestBuilder<ScreenTimeWorker>()
            .setInputData(input)
            .setConstraints(
                Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build(),
            )
            .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 10, TimeUnit.SECONDS)
            .build()
        WorkManager.getInstance(context).enqueueUniqueWork(
            uniqueWorkName(request.id),
            ExistingWorkPolicy.KEEP,
            work,
        )
    }

    internal fun isExpired(expiresAt: Instant, now: Instant): Boolean = !now.isBefore(expiresAt)

    internal fun retryDelayFits(expiresAt: Instant, now: Instant): Boolean =
        Duration.between(now, expiresAt).seconds > 0
}
