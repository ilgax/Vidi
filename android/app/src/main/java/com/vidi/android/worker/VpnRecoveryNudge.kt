package com.vidi.android.worker

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import android.os.SystemClock
import androidx.core.app.NotificationCompat
import androidx.core.app.NotificationManagerCompat
import com.vidi.android.MainActivity
import com.vidi.android.R
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.api.VpnRecoveryRequest
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeoutOrNull

internal data class AuthenticatedVpnRecovery(val request: VpnRecoveryRequest, val serverTime: String?, val identity: String)

/** A routing hint and delivered priority select a wake opportunity, never a command. */
internal object VpnRecoveryNudge {
    const val ACTION = "vpn_recovery_checkin"
    const val CALLBACK_BUDGET_MS = 4_000L

    suspend fun handle(
        action: String?, deliveredHigh: Boolean,
        showNotification: () -> Boolean,
        fetch: suspend () -> AuthenticatedVpnRecovery?,
        accept: suspend (AuthenticatedVpnRecovery) -> Unit,
        fallback: () -> Unit,
    ) {
        try {
            if (action != ACTION || !deliveredHigh || !showNotification()) return
            withTimeoutOrNull(CALLBACK_BUDGET_MS) {
                fetch()?.let { accept(it) }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            // Authenticated check-in remains durable when the network/window is unavailable.
        } finally {
            fallback()
        }
    }

    suspend fun receive(context: Context, action: String?, deliveredHigh: Boolean) {
        val started = SystemClock.elapsedRealtime()
        handle(action, deliveredHigh,
            showNotification = { VpnRecoveryNudgeNotification.show(context) },
            fetch = {
                val store = DeviceStore(context)
                val identity = store.deviceIdFlow.first()
                if (identity.isNullOrEmpty()) null else {
                    ApiClient.updateDeviceId(identity)
                    val response = ApiClient.api.checkin(CheckinRequestBody(
                        protection_health = ProtectionHealthCollector(context).collect(),
                    ))
                    val data = response.body()?.data
                    // Do not apply commands to a different enrollment after a concurrent logout.
                    if (response.isSuccessful && store.deviceIdFlow.first() == identity) {
                        data?.lock?.let { EnforcementRuntime.get(context).applyAuthoritativeLock(it) }
                        data?.vpn_recovery_request?.let { AuthenticatedVpnRecovery(it, data.server_time, identity) }
                    } else null
                }
            },
            accept = { command -> VpnRecoveryCommands.accept(context, command.request, command.serverTime, command.identity,
                foregroundWindowUntilMs = started + CALLBACK_BUDGET_MS, fetchedSinceMs = started) },
            fallback = { HeartbeatWorker.triggerNow(context) },
        )
    }
}

internal object VpnRecoveryNudgeNotification {
    private const val CHANNEL = "vpn_recovery_request"
    private const val ID = 98

    fun canShow(context: Context): Boolean {
        if (!NotificationManagerCompat.from(context).areNotificationsEnabled()) return false
        return Build.VERSION.SDK_INT < 26 ||
            context.getSystemService(NotificationManager::class.java).getNotificationChannel(CHANNEL)?.importance != NotificationManager.IMPORTANCE_NONE
    }

    fun show(context: Context): Boolean = runCatching {
        if (!canShow(context)) return false
        val manager = context.getSystemService(NotificationManager::class.java)
        if (Build.VERSION.SDK_INT >= 26) manager.createNotificationChannel(NotificationChannel(
            CHANNEL, context.getString(R.string.vpn_recovery_request_channel), NotificationManager.IMPORTANCE_DEFAULT,
        ))
        val open = PendingIntent.getActivity(context, ID, Intent(context, MainActivity::class.java),
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE)
        manager.notify(ID, NotificationCompat.Builder(context, CHANNEL)
            .setSmallIcon(R.drawable.ic_stat_vidi)
            .setContentTitle(context.getString(R.string.vpn_recovery_request_title))
            .setContentText(context.getString(R.string.vpn_recovery_request_text))
            .setContentIntent(open).setAutoCancel(true).setOnlyAlertOnce(true).setTimeoutAfter(300_000).build())
        true
    }.getOrDefault(false)
}
