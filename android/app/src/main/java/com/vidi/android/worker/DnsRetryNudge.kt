package com.vidi.android.worker

import android.content.Context
import android.os.SystemClock
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.api.DnsRetryRequest
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull

internal data class AuthenticatedDnsRetry(
    val request: DnsRetryRequest,
    val serverTime: String?,
    val identity: String,
)

/**
 * A teacher DNS retry nudge only wakes the device. The authenticated check-in
 * delivers the durable request; the actual probe runs in the durable check
 * worker, so push delivery is never treated as recovery.
 */
internal object DnsRetryNudge {
    const val ACTION = "dns_retry_checkin"
    const val CALLBACK_BUDGET_MS = 4_000L

    suspend fun receive(context: Context, action: String?) {
        if (action != ACTION) return
        val started = SystemClock.elapsedRealtime()
        try {
            withTimeoutOrNull(CALLBACK_BUDGET_MS) {
                val store = DeviceStore(context)
                val identity = store.deviceIdFlow.first()
                if (identity.isNullOrEmpty()) return@withTimeoutOrNull
                ApiClient.updateDeviceId(identity)
                val response = ApiClient.api.checkin(
                    CheckinRequestBody(
                        protection_health = ProtectionHealthCollector(context).collect(),
                    ),
                )
                val data = response.body()?.data
                // Do not apply commands to a different enrollment after a concurrent logout.
                if (response.isSuccessful && store.deviceIdFlow.first() == identity) {
                    data?.lock?.let { EnforcementRuntime.get(context).applyAuthoritativeLock(it) }
                    data?.dns_retry_request?.let { request ->
                        DnsRetryCommands.accept(
                            context,
                            request,
                            data.server_time,
                            identity,
                            fetchedSinceMs = started,
                        )
                    }
                }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Authenticated check-in remains durable when the network/window is unavailable.
        } finally {
            HeartbeatWorker.triggerNow(context)
        }
    }
}