package com.vidi.android.update

import android.Manifest
import android.annotation.SuppressLint
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.util.Log
import androidx.core.app.NotificationCompat
import androidx.core.content.ContextCompat
import com.vidi.android.MainActivity
import com.vidi.android.R

/**
 * Owns only the persistent maintenance notification for a mandatory update.
 * It never invokes Play Core and never launches an activity by itself.
 */
internal object MandatoryUpdateNotification {
    const val NOTIFICATION_ID = 2001

    private const val TAG = "MandatoryUpdateNotification"
    private const val LEGACY_CHANNEL_ID = "app_update_required"
    private const val CHANNEL_ID = "app_update_required_v2"
    private const val PENDING_INTENT_REQUEST_CODE = 2001

    fun sync(
        context: Context,
        requirement: UpdateRequirement,
    ): MandatoryUpdateNotificationAction {
        val appContext = context.applicationContext
        val manager = appContext.getSystemService(NotificationManager::class.java)
            ?: return MandatoryUpdateNotificationAction.KEEP
        val notificationState = currentNotificationState(manager)

        // The v2 channel is intentionally created once. Android will preserve
        // any user-selected channel settings instead of allowing a later sync
        // to silently raise or otherwise override them.
        if (requirement == UpdateRequirement.IMMEDIATE) {
            createChannel(appContext, manager)
        }

        if (
            requirement == UpdateRequirement.IMMEDIATE &&
            notificationAvailability(appContext, manager) == NotificationAvailability.BLOCKED
        ) {
            if (notificationState != MandatoryUpdateNotificationState.ABSENT) {
                manager.cancel(NOTIFICATION_ID)
                Log.i(TAG, "Mandatory update notification cleared")
                return MandatoryUpdateNotificationAction.CLEAR
            }
            return MandatoryUpdateNotificationAction.KEEP
        }

        val action = reconcileMandatoryUpdateNotification(requirement, notificationState)
        when (action) {
            MandatoryUpdateNotificationAction.SHOW -> post(appContext, manager)
            MandatoryUpdateNotificationAction.MIGRATE -> {
                manager.cancel(NOTIFICATION_ID)
                post(appContext, manager)
                Log.i(TAG, "Migrated mandatory update notification to alerting channel")
            }
            MandatoryUpdateNotificationAction.CLEAR -> {
                manager.cancel(NOTIFICATION_ID)
                Log.i(TAG, "Mandatory update notification cleared")
            }
            MandatoryUpdateNotificationAction.KEEP -> Unit
        }
        return action
    }

    fun cancel(context: Context) {
        context.applicationContext
            .getSystemService(NotificationManager::class.java)
            ?.cancel(NOTIFICATION_ID)
    }

    @SuppressLint("MissingPermission")
    private fun post(context: Context, manager: NotificationManager) {
        createChannel(context, manager)
        if (notificationAvailability(context, manager) == NotificationAvailability.BLOCKED) {
            return
        }
        val tapIntent = Intent(context, MainActivity::class.java).apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
            addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
            putExtra(MainActivity.EXTRA_REQUIRED_UPDATE, true)
        }
        val pendingIntent = PendingIntent.getActivity(
            context,
            PENDING_INTENT_REQUEST_CODE,
            tapIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val notification = NotificationCompat.Builder(context, CHANNEL_ID)
            .setSmallIcon(R.drawable.ic_stat_vidi)
            .setContentTitle(context.getString(R.string.mandatory_update_notification_title))
            .setContentText(context.getString(R.string.mandatory_update_notification_text))
            .setContentIntent(pendingIntent)
            .setOngoing(true)
            .setAutoCancel(false)
            .setOnlyAlertOnce(true)
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setCategory(NotificationCompat.CATEGORY_STATUS)
            .setVisibility(NotificationCompat.VISIBILITY_PUBLIC)
            .build()
        try {
            manager.notify(NOTIFICATION_ID, notification)
            Log.i(TAG, "Mandatory update notification posted")
        } catch (_: SecurityException) {
            // Runtime notification permission can be revoked between the
            // check above and notify(). Foreground enforcement still works.
        }
    }

    private fun createChannel(context: Context, manager: NotificationManager) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        if (manager.getNotificationChannel(CHANNEL_ID) != null) return

        manager.createNotificationChannel(
            NotificationChannel(
                CHANNEL_ID,
                context.getString(R.string.mandatory_update_notification_channel_name),
                NotificationManager.IMPORTANCE_HIGH,
            ).apply {
                description = context.getString(
                    R.string.mandatory_update_notification_channel_description,
                )
                setShowBadge(false)
            },
        )
    }

    private fun currentNotificationState(
        manager: NotificationManager,
    ): MandatoryUpdateNotificationState =
        runCatching {
            val active = manager.activeNotifications.firstOrNull { it.id == NOTIFICATION_ID }
                ?: return@runCatching MandatoryUpdateNotificationState.ABSENT

            if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) {
                MandatoryUpdateNotificationState.CURRENT_CHANNEL
            } else {
                when (active.notification.channelId) {
                    CHANNEL_ID -> MandatoryUpdateNotificationState.CURRENT_CHANNEL
                    LEGACY_CHANNEL_ID -> MandatoryUpdateNotificationState.LEGACY_CHANNEL
                    // An unexpected channel is stale by definition. Repost it
                    // on the current channel so no orphaned notification is kept.
                    else -> MandatoryUpdateNotificationState.LEGACY_CHANNEL
                }
            }
        }.getOrDefault(MandatoryUpdateNotificationState.ABSENT)

    private enum class NotificationAvailability {
        AVAILABLE,
        BLOCKED,
    }

    private fun notificationAvailability(
        context: Context,
        manager: NotificationManager,
    ): NotificationAvailability = runCatching {
        val permissionAllowed =
            Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU ||
                ContextCompat.checkSelfPermission(
                    context,
                    Manifest.permission.POST_NOTIFICATIONS,
                ) == PackageManager.PERMISSION_GRANTED
        if (!permissionAllowed || !manager.areNotificationsEnabled()) {
            return@runCatching NotificationAvailability.BLOCKED
        }
        if (
            Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
            manager.getNotificationChannel(CHANNEL_ID)?.importance ==
                NotificationManager.IMPORTANCE_NONE
        ) {
            return@runCatching NotificationAvailability.BLOCKED
        }
        NotificationAvailability.AVAILABLE
    }.getOrDefault(NotificationAvailability.BLOCKED)
}
