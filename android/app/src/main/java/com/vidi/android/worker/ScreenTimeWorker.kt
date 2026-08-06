package com.vidi.android.worker

import android.app.KeyguardManager
import android.content.Context
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import androidx.work.CoroutineWorker
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.ScreenTimeCheckinBody
import com.vidi.android.data.api.ScreenTimeRequest
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.flow.first
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.time.Instant
import java.time.ZoneId

internal object ScreenTimePayloadPolicy {
    const val MAX_BODY_BYTES = 256 * 1024

    private val json = Json { encodeDefaults = true }

    fun fit(body: ScreenTimeCheckinBody): ScreenTimeCheckinBody {
        val retained = body.apps
            .take(ScreenTimeUsageProcessor.MAX_APPS)
            .toMutableList()
        while (true) {
            val candidate = body.copy(apps = retained)
            if (encodedSize(candidate) <= MAX_BODY_BYTES) return candidate
            if (retained.isEmpty()) {
                check(encodedSize(candidate) <= MAX_BODY_BYTES) {
                    "screen-time request metadata exceeds the server body limit"
                }
                return candidate
            }
            retained.removeAt(retained.lastIndex)
        }
    }

    fun encodedSize(body: ScreenTimeCheckinBody): Int =
        json.encodeToString(body).toByteArray(Charsets.UTF_8).size

    fun deviceTimezone(zoneId: String): String =
        zoneId.takeIf { it in ZoneId.getAvailableZoneIds() && it.length <= 128 }.orEmpty()
}

internal fun hasUsableNetwork(context: Context): Boolean {
    val connectivity = context.getSystemService(ConnectivityManager::class.java) ?: return false
    val network = connectivity.activeNetwork ?: return false
    val capabilities = connectivity.getNetworkCapabilities(network) ?: return false
    return capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
}

class ScreenTimeWorker(
    appContext: Context,
    workerParameters: WorkerParameters,
) : CoroutineWorker(appContext, workerParameters) {
    override suspend fun doWork(): Result {
        val request = requestFromInput() ?: return Result.failure()
        val store = DeviceStore(applicationContext)
        if (store.hasCompletedScreenTimeRequest(request.id)) return Result.success()

        val expiresAt = try {
            ScreenTimeRequestParser.parseInstant(request.expires_at)
        } catch (_: RuntimeException) {
            return Result.failure()
        }
        val now = Instant.now()
        if (!now.isBefore(expiresAt)) {
            store.markScreenTimeRequestCompleted(request.id)
            return Result.success()
        }

        val deviceId = store.deviceIdFlow.first()
        if (deviceId.isNullOrBlank()) return Result.failure()
        ApiClient.updateDeviceId(deviceId)

        val keyguard = applicationContext.getSystemService(KeyguardManager::class.java)
        val decision = ScreenTimeWorkerPolicy.decide(
            now = now,
            expiresAt = expiresAt,
            networkAvailable = hasUsableNetwork(applicationContext),
            deviceLocked = keyguard?.isKeyguardLocked == true,
            usageAccessState = UsageAccessChecker(applicationContext).state(),
        )
        return when (decision) {
            ScreenTimeWorkDecision.EXPIRED -> {
                store.markScreenTimeRequestCompleted(request.id)
                Result.success()
            }
            ScreenTimeWorkDecision.RETRY -> Result.retry()
            ScreenTimeWorkDecision.PERMISSION_DENIED -> submit(
                store,
                permissionDeniedBody(request),
                expiresAt,
            )
            ScreenTimeWorkDecision.COLLECT -> collectAndSubmit(store, request, expiresAt)
        }
    }

    private suspend fun collectAndSubmit(
        store: DeviceStore,
        request: ScreenTimeRequest,
        expiresAt: Instant,
    ): Result = try {
        val rangeStart = ScreenTimeRequestParser.parseInstant(request.range_start)
        val rangeEnd = ScreenTimeRequestParser.parseInstant(request.range_end)
        val collected = ScreenTimeUsageCollector(applicationContext).collect(rangeStart, rangeEnd)
        val apps = if (store.stealthModeFlow.first()) {
            ScreenTimeRedactionPolicy.redact(
                collected,
                store.hiddenScreenTimePackagesFlow.first(),
            )
        } else {
            collected
        }
        if (!Instant.now().isBefore(expiresAt)) {
            store.markScreenTimeRequestCompleted(request.id)
            Result.success()
        } else {
            val body = ScreenTimePayloadPolicy.fit(
                ScreenTimeCheckinBody(
                    status = "completed",
                    request_id = request.id,
                    // Core accepts the immutable range_end boundary as captured_at.
                    captured_at = request.range_end,
                    device_timezone = ScreenTimePayloadPolicy.deviceTimezone(ZoneId.systemDefault().id),
                    apps = apps,
                ),
            )
            submit(store, body, expiresAt)
        }
    } catch (_: SecurityException) {
        if (!Instant.now().isBefore(expiresAt)) {
            store.markScreenTimeRequestCompleted(request.id)
            Result.success()
        } else {
            submit(store, permissionDeniedBody(request), expiresAt)
        }
    } catch (_: RuntimeException) {
        Result.retry()
    }

    private fun permissionDeniedBody(request: ScreenTimeRequest): ScreenTimeCheckinBody =
        ScreenTimeCheckinBody(
            status = "permission_denied",
            request_id = request.id,
            captured_at = Instant.now().toString(),
            device_timezone = ScreenTimePayloadPolicy.deviceTimezone(ZoneId.systemDefault().id),
        )

    private suspend fun submit(
        store: DeviceStore,
        body: ScreenTimeCheckinBody,
        expiresAt: Instant? = null,
    ): Result = try {
        if (expiresAt != null && !Instant.now().isBefore(expiresAt)) {
            store.markScreenTimeRequestCompleted(body.request_id)
            Result.success()
        } else {
            val response = ApiClient.api.submitScreenTime(body)
            when {
                response.isSuccessful || response.code() == 404 || response.code() == 409 -> {
                    store.markScreenTimeRequestCompleted(body.request_id)
                    Result.success()
                }
                response.code() in 400..499 && response.code() != 408 && response.code() != 429 -> {
                    store.markScreenTimeRequestCompleted(body.request_id)
                    Result.failure()
                }
                else -> Result.retry()
            }
        }
    } catch (_: Exception) {
        Result.retry()
    }

    private fun requestFromInput(): ScreenTimeRequest? = try {
        val raw = ScreenTimeRequest(
            id = requireNotNull(inputData.getString(KEY_REQUEST_ID)),
            range_start = requireNotNull(inputData.getString(KEY_RANGE_START)),
            range_end = requireNotNull(inputData.getString(KEY_RANGE_END)),
            expires_at = requireNotNull(inputData.getString(KEY_EXPIRES_AT)),
        )
        ScreenTimeRequestParser.fromHeartbeat(raw)
    } catch (_: RuntimeException) {
        null
    }

    companion object {
        const val KEY_REQUEST_ID = "request_id"
        const val KEY_RANGE_START = "range_start"
        const val KEY_RANGE_END = "range_end"
        const val KEY_EXPIRES_AT = "expires_at"
    }
}
