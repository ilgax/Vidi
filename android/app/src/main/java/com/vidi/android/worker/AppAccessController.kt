package com.vidi.android.worker

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.SystemClock
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import com.vidi.android.MainActivity
import com.vidi.android.R
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.AppAccessRequest
import com.vidi.android.data.api.AppAccessState
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull
import java.time.Duration
import java.time.Instant

/** Only a response from the authenticated API can construct this short-lived
 * authorization. Never persisted: reboot, enrollment change and network failure
 * require a new online check. Device wall time is deliberately absent. */
internal fun appAccessValid(
    state: AppAccessState?, identity: String, packageName: String,
    startedElapsed: Long, nowElapsed: Long,
): Boolean = runCatching {
    if (state == null || !state.allowed || !state.requests_allowed || state.grant_id.isNullOrBlank() ||
        state.student_id.isBlank() || state.device_id != identity.split('.').getOrNull(1) ||
        state.package_name != packageName || nowElapsed < startedElapsed) return false
    val elapsed = nowElapsed - startedElapsed
    // Count the entire network round trip against the server's remaining time.
    val remaining = Duration.between(Instant.parse(state.server_time), Instant.parse(state.expires_at)).toMillis()
    elapsed < minOf(remaining, 1_000L)
}.getOrDefault(false)

internal class AppAccessController(private val context: Context, private val store: DeviceStore) {
    suspend fun check(packageName: String): Pair<Boolean, AppAccessState?> {
        val identity = store.deviceIdFlow.first() ?: return false to null
        val started = SystemClock.elapsedRealtime()
        val state = try {
            withTimeoutOrNull(750L) {
                ApiClient.api.appAccessState(packageName).takeIf { it.isSuccessful }?.body()?.data
            }
        } catch (cancelled: CancellationException) { throw cancelled
        } catch (_: Exception) { null }
        if (store.deviceIdFlow.first() != identity) return false to null
        state?.request?.let { runCatching { AppAccessNotifications.show(context, identity, it) } }
        return appAccessValid(state, identity, packageName, started, SystemClock.elapsedRealtime()) to state
    }
}

/** Visible decisions come from authenticated check-in/state, never FCM data. */
internal object AppAccessNotifications {
    suspend fun receive(context: Context) {
        try {
            withTimeoutOrNull(4_000L) {
                val store = DeviceStore(context)
                val identity = store.deviceIdFlow.first() ?: return@withTimeoutOrNull
                val response = ApiClient.api.checkin(com.vidi.android.data.api.CheckinRequestBody())
                if (response.isSuccessful && store.deviceIdFlow.first() == identity) {
                    response.body()?.data?.lock?.let { EnforcementRuntime.get(context).applyAuthoritativeLock(it) }
                    response.body()?.data?.app_access_decisions?.forEach { show(context, identity, it) }
                }
            }
        } catch (cancelled: CancellationException) { throw cancelled
        } catch (_: Exception) {
            // Decisions remain in authenticated check-in for durable retry.
        } finally { HeartbeatWorker.triggerNow(context) }
    }

    @Synchronized
    fun show(context: Context, identity: String, request: AppAccessRequest) {
        if (request.device_id != identity.split('.').getOrNull(1) || request.status !in listOf("approved", "denied")) return
        if (request.status == "approved" && request.grant?.status != "active") {
            context.getSystemService(NotificationManager::class.java).cancel(request.id.hashCode())
            return
        }
        val prefs = context.getSharedPreferences("app_access_notifications", Context.MODE_PRIVATE)
        val key = "${request.device_id}:${request.id}:${request.status}"
        val seen = prefs.getString("seen", "").orEmpty().split("|").filter { it.isNotEmpty() }
        if (key in seen || !NotificationManagerCompat.from(context).areNotificationsEnabled()) return
        val manager = context.getSystemService(NotificationManager::class.java)
        val channel = "app_access_decisions"
        manager.createNotificationChannel(NotificationChannel(channel, context.getString(R.string.access_channel), NotificationManager.IMPORTANCE_HIGH))
        val approved = request.status == "approved"
        val title = context.getString(if (approved) R.string.access_approved else R.string.access_denied)
        val body = context.getString(if (approved) R.string.access_approved_message else R.string.access_denied_message, request.app_label)
        val intent = PendingIntent.getActivity(context, 0, Intent(context, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
        runCatching {
            manager.notify(request.id.hashCode(), NotificationCompat.Builder(context, channel)
                .setSmallIcon(R.drawable.ic_stat_vidi).setContentTitle(title).setContentText(body)
                .setContentIntent(intent).setAutoCancel(true).setOnlyAlertOnce(true).build())
        }.onSuccess { prefs.edit().putString("seen", (seen + key).takeLast(200).joinToString("|")).apply() }
    }
}
