package com.vidi.android.worker

import android.content.Context
import android.os.SystemClock
import androidx.work.*
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.DnsRetryReport
import com.vidi.android.data.api.DnsRetryRequest
import com.vidi.android.data.local.DeviceStore
import java.time.Duration
import java.time.Instant
import java.util.UUID
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.Serializable
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

internal object DnsRetryCommandPolicy {
    fun shouldAccept(
        id: String,
        previous: StoredDnsRetryRequest?,
        identityKey: String,
        completed: List<String>,
    ): Boolean = id !in completed &&
        !(previous?.request?.id == id && previous.deviceKey == identityKey && previous.status != "received")

    fun valid(request: DnsRetryRequest, serverTime: String?): Boolean = runCatching {
        UUID.fromString(request.id)
        val now = Instant.parse(serverTime ?: return false)
        val expiry = Instant.parse(request.expires_at)
        expiry.isAfter(now) && !expiry.isAfter(now.plusSeconds(300))
    }.getOrDefault(false)

    /**
     * Maps a typed forced-probe result. null means the DNS controller was
     * unavailable: keep the request pending. FAIL_CLOSED disables emergency
     * fallback by taking the breaker out of DEGRADED, so it is neither
     * recovery nor "still degraded": report the distinct check_failed result
     * instead of fabricating success.
     */
    fun checkStatus(result: ForcedDnsProbeResult?): String = when (result) {
        null -> "received"
        ForcedDnsProbeResult.RECOVERED -> "recovered"
        ForcedDnsProbeResult.STILL_DEGRADED -> "still_degraded"
        ForcedDnsProbeResult.FAIL_CLOSED -> "check_failed"
    }

    fun isTerminal(status: String): Boolean =
        status == "recovered" || status == "still_degraded" || status == "check_failed"
}

@Serializable
internal data class StoredDnsRetryRequest(
    val request: DnsRetryRequest,
    val deviceKey: String,
    val status: String = "received",
    val acknowledged: Boolean = false,
    val deadlineElapsedMs: Long = 0L,
)

/**
 * Teacher-requested DNS retry: durable receipt, one bounded check worker and
 * an authenticated result report. FCM only wakes the device; the authenticated
 * check-in remains authoritative and an offline device keeps the request
 * pending until it checks in or the request expires.
 */
internal object DnsRetryCommands {
    private val mutex = Mutex()
    private val json = Json { ignoreUnknownKeys = true; encodeDefaults = true }

    private fun prefs(context: Context) =
        context.getSharedPreferences("vidi_dns_retry", Context.MODE_PRIVATE)

    private fun read(context: Context): StoredDnsRetryRequest? = runCatching {
        json.decodeFromString<StoredDnsRetryRequest>(
            prefs(context).getString("request", null) ?: return null,
        )
    }.getOrNull()

    private fun save(context: Context, state: StoredDnsRetryRequest) {
        prefs(context).edit().putString("request", json.encodeToString(state)).commit()
    }

    private fun identityKey(token: String): String =
        java.security.MessageDigest.getInstance("SHA-256")
            .digest(token.toByteArray()).joinToString("") { "%02x".format(it) }

    private fun completed(context: Context): List<String> = runCatching {
        json.decodeFromString<List<String>>(prefs(context).getString("completed_requests", "[]")!!)
    }.getOrDefault(emptyList())

    private fun rememberCompleted(context: Context, id: String) {
        prefs(context).edit().putString(
            "completed_requests",
            json.encodeToString((completed(context).filterNot { it == id } + id).takeLast(32)),
        ).commit()
    }

    suspend fun accept(
        context: Context,
        request: DnsRetryRequest,
        serverTime: String?,
        expectedIdentity: String,
        fetchedSinceMs: Long = SystemClock.elapsedRealtime(),
    ) = mutex.withLock {
        if (!DnsRetryCommandPolicy.valid(request, serverTime)) return@withLock
        val deviceId = DeviceStore(context).deviceIdFlow.first() ?: return@withLock
        if (deviceId != expectedIdentity) return@withLock
        val key = identityKey(deviceId)
        val previous = read(context)
        if (!DnsRetryCommandPolicy.shouldAccept(request.id, previous, key, completed(context))) return@withLock
        val deadline = fetchedSinceMs + Duration.between(
            Instant.parse(serverTime), Instant.parse(request.expires_at),
        ).toMillis()
        val state = StoredDnsRetryRequest(request, key, deadlineElapsedMs = deadline)
        save(context, state)
        if (SystemClock.elapsedRealtime() >= deadline) {
            save(context, state.copy(status = "expired", acknowledged = true))
            rememberCompleted(context, request.id)
            return@withLock
        }
        schedule(context)
    }

    /**
     * Runs the forced probe when the DNS controller is running and reports the
     * durable result. Returns true when the check completed (or nothing was
     * pending); false means the controller is not running yet and a later
     * authenticated check-in or retry should resume it.
     */
    suspend fun check(context: Context): Boolean = mutex.withLock {
        val state = read(context) ?: return@withLock true
        if (state.acknowledged) return@withLock true
        val identity = DeviceStore(context).deviceIdFlow.first() ?: return@withLock true
        if (identityKey(identity) != state.deviceKey) return@withLock true
        if (SystemClock.elapsedRealtime() >= state.deadlineElapsedMs) {
            save(context, state.copy(status = "expired", acknowledged = true))
            rememberCompleted(context, state.request.id)
            return@withLock true
        }
        if (DnsRetryCommandPolicy.isTerminal(state.status)) {
            // The probe already produced a final result; only retry delivery.
            if (post(context, state)) {
                save(context, state.copy(acknowledged = true))
                rememberCompleted(context, state.request.id)
            }
            return@withLock true
        }
        if (!VidiVpnService.isDnsControllerRunning()) {
            // Truthful pending state: the device received the request but the
            // DNS controller is not running. Never claim a recovery.
            post(context, state)
            return@withLock false
        }
        val checking = state.copy(status = "checking")
        save(context, checking)
        post(context, checking)
        val probeResult = try {
            VidiVpnService.forceImmediateDnsProbe()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }
        if (probeResult == null) {
            save(context, state.copy(status = "received"))
            return@withLock false
        }
        val result = checking.copy(status = DnsRetryCommandPolicy.checkStatus(probeResult))
        val delivered = post(context, result)
        if (delivered) {
            save(context, result.copy(acknowledged = true))
            rememberCompleted(context, state.request.id)
        }
        true
    }

    /** Best-effort report of the stored status; heartbeats also call this. */
    suspend fun upload(context: Context): Boolean = mutex.withLock {
        val state = read(context) ?: return@withLock true
        if (state.acknowledged) return@withLock true
        val identity = DeviceStore(context).deviceIdFlow.first() ?: return@withLock true
        if (identityKey(identity) != state.deviceKey) return@withLock true
        val delivered = post(context, state)
        if (delivered && DnsRetryCommandPolicy.isTerminal(state.status)) {
            save(context, state.copy(acknowledged = true))
            rememberCompleted(context, state.request.id)
        }
        delivered
    }

    /**
     * Resume a pending durable request from an authenticated check-in: probe
     * when the controller is running, otherwise only report what is known.
     */
    suspend fun resume(context: Context) {
        val state = read(context) ?: return
        if (state.acknowledged) return
        if (VidiVpnService.isDnsControllerRunning()) check(context) else upload(context)
    }

    private suspend fun post(context: Context, stored: StoredDnsRetryRequest): Boolean {
        return try {
            val token = DeviceStore(context).deviceIdFlow.first() ?: return true
            if (identityKey(token) != stored.deviceKey) return true
            ApiClient.updateDeviceId(token)
            val response = ApiClient.api.reportDnsRetry(
                DnsRetryReport(stored.request.id, stored.status),
            )
            val terminal = DnsRetryCommandPolicy.isTerminal(stored.status)
            if ((response.isSuccessful && response.body()?.data == stored.request.id) ||
                response.code() in setOf(404, 410)
            ) {
                terminal || response.code() in setOf(404, 410)
            } else false
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            false
        }
    }

    private fun schedule(context: Context) {
        WorkManager.getInstance(context).enqueueUniqueWork(
            "dns_retry_check",
            ExistingWorkPolicy.REPLACE,
            OneTimeWorkRequestBuilder<DnsRetryCheckWorker>()
                .setInitialDelay(5, TimeUnit.SECONDS)
                .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
                .setBackoffCriteria(BackoffPolicy.LINEAR, 10, TimeUnit.SECONDS)
                .build(),
        )
    }
}

class DnsRetryCheckWorker(
    context: Context,
    params: WorkerParameters,
) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result = when {
        DnsRetryCommands.check(applicationContext) -> Result.success()
        runAttemptCount >= 30 -> Result.failure() // Later authenticated heartbeats can still resume the request.
        else -> Result.retry()
    }
}