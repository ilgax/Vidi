package com.vidi.android.worker

import android.content.Context
import androidx.work.*
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.VpnRecoveryReport
import com.vidi.android.data.api.VpnRecoveryRequest
import com.vidi.android.data.local.DeviceStore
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

internal object VpnRecoveryCommandPolicy {
    fun shouldAccept(id: String, previous: StoredVpnRequest?, identityKey: String, completed: List<String>): Boolean =
        id !in completed && !(previous?.request?.id == id && previous.deviceKey == identityKey && previous.status != "received")

    fun valid(request: VpnRecoveryRequest, serverTime: String?): Boolean = runCatching {
        UUID.fromString(request.id)
        val now = Instant.parse(serverTime ?: return false)
        val expiry = Instant.parse(request.expires_at)
        expiry.isAfter(now) && !expiry.isAfter(now.plusSeconds(300))
    }.getOrDefault(false)

    fun result(outcome: String, active: Boolean): String = when {
        outcome == "already_running" && active -> "already_running"
        active -> "succeeded"
        outcome in setOf("service_start_requested", "tunnel_recovery_requested", "recovering") -> "recovering"
        outcome == "unenrolled" -> "monitoring_not_expected"
        else -> outcome
    }
}

@Serializable
internal data class StoredVpnRequest(
    val request: VpnRecoveryRequest,
    val deviceKey: String,
    val status: String = "received",
    val acknowledged: Boolean = false,
)

/** Authenticated requests only. One durable record and one bounded delivery worker; no reconnect loop. */
internal object VpnRecoveryCommands {
    private val mutex = Mutex()
    private val json = Json { ignoreUnknownKeys = true; encodeDefaults = true }
    private fun prefs(context: Context) = context.getSharedPreferences("vidi_vpn_resilience", Context.MODE_PRIVATE)
    private fun read(context: Context): StoredVpnRequest? = runCatching {
        json.decodeFromString<StoredVpnRequest>(prefs(context).getString("request", null) ?: return null)
    }.getOrNull()
    private fun save(context: Context, state: StoredVpnRequest) {
        prefs(context).edit().putString("request", json.encodeToString(state)).commit()
    }

    private fun identityKey(token: String): String = java.security.MessageDigest.getInstance("SHA-256")
        .digest(token.toByteArray()).joinToString("") { "%02x".format(it) }

    private fun completed(context: Context): List<String> = runCatching {
        json.decodeFromString<List<String>>(prefs(context).getString("completed_requests", "[]")!!)
    }.getOrDefault(emptyList())

    private fun rememberCompleted(context: Context, id: String) {
        prefs(context).edit().putString("completed_requests", json.encodeToString(
            (completed(context).filterNot { it == id } + id).takeLast(32))).commit()
    }

    suspend fun accept(context: Context, request: VpnRecoveryRequest, serverTime: String?) = mutex.withLock {
        if (!VpnRecoveryCommandPolicy.valid(request, serverTime)) return@withLock
        val deviceId = DeviceStore(context).deviceIdFlow.first() ?: return@withLock
        val key = identityKey(deviceId)
        val previous = read(context)
        if (!VpnRecoveryCommandPolicy.shouldAccept(request.id, previous, key, completed(context))) return@withLock
        val state = StoredVpnRequest(request, key)
        val deadline = android.os.SystemClock.elapsedRealtime() + java.time.Duration.between(
            Instant.parse(serverTime), Instant.parse(request.expires_at)).toMillis()
        save(context, state)
        schedule(context)
        // Receipt is independently recorded before recovery; a failed upload is retried with the result.
        post(context, state)
        if (read(context)?.acknowledged == true || android.os.SystemClock.elapsedRealtime() >= deadline) {
            save(context, state.copy(status = "expired", acknowledged = true))
            rememberCompleted(context, request.id)
            return@withLock
        }
        val outcome = VidiVpnService.reconcile(context, "teacher_request")
        save(context, state.copy(status = VpnRecoveryCommandPolicy.result(outcome,
            VidiVpnService.isServicePresent() && VidiVpnService.connectionState.value)))
        post(context, read(context)!!)
    }

    suspend fun upload(context: Context): Boolean = mutex.withLock {
        val state = read(context) ?: return@withLock true
        if (state.acknowledged) return@withLock true
        val identity = DeviceStore(context).deviceIdFlow.first() ?: return@withLock true
        if (identityKey(identity) != state.deviceKey) return@withLock true
        post(context, state)
    }

    private suspend fun post(context: Context, stored: StoredVpnRequest): Boolean {
        val active = VidiVpnService.isServicePresent() && VidiVpnService.connectionState.value
        val status = when {
            stored.status == "recovering" && active -> "succeeded"
            stored.status in setOf("succeeded", "already_running") && !active -> "recovering"
            else -> stored.status
        }
        return try {
            val token = DeviceStore(context).deviceIdFlow.first() ?: return true
            if (identityKey(token) != stored.deviceKey) return true
            ApiClient.updateDeviceId(token)
            val response = ApiClient.api.reportVpnRecovery(VpnRecoveryReport(stored.request.id, status, active))
            val terminal = status !in setOf("received", "recovering")
            if ((response.isSuccessful && response.body()?.data == stored.request.id) || response.code() in setOf(404, 410)) {
                val done = terminal || response.code() in setOf(404, 410)
                save(context, stored.copy(status = status, acknowledged = done))
                if (done) rememberCompleted(context, stored.request.id)
                done
            } else false
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) { false }
    }

    private fun schedule(context: Context) {
        WorkManager.getInstance(context).enqueueUniqueWork("vpn_recovery_report", ExistingWorkPolicy.REPLACE,
            OneTimeWorkRequestBuilder<VpnRecoveryReportWorker>()
                .setInitialDelay(5, TimeUnit.SECONDS)
                .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
                .setBackoffCriteria(BackoffPolicy.LINEAR, 10, TimeUnit.SECONDS).build())
    }
}

class VpnRecoveryReportWorker(context: Context, params: WorkerParameters) : CoroutineWorker(context, params) {
    override suspend fun doWork(): Result = when {
        VpnRecoveryCommands.upload(applicationContext) -> Result.success()
        runAttemptCount >= 30 -> Result.failure() // Later authenticated heartbeats can still deliver the persisted result.
        else -> Result.retry()
    }
}
