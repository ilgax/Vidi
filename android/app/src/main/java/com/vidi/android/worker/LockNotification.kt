package com.vidi.android.worker

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import com.vidi.android.R
import com.vidi.android.ui.LockActivity
import com.vidi.android.ui.LockExpiryPolicy

internal object LockNotification {
    const val REMOTE_LOCK_ID = 1001

    fun show(
        context: Context,
        until: String?,
        message: String?,
        imageUrl: String?,
    ) {
        val lockIntent = Intent(context, LockActivity::class.java).apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            putExtra("until", until)
            putExtra("message", message)
            putExtra("image_url", imageUrl)
        }
        val fullScreenPendingIntent = PendingIntent.getActivity(
            context,
            0,
            lockIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val channelId = "vidi_lock_channel"
        val manager =
            context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        if (manager.getNotificationChannel(channelId) == null) {
            manager.createNotificationChannel(
                NotificationChannel(
                    channelId,
                    context.getString(R.string.device_lock_channel_name),
                    NotificationManager.IMPORTANCE_HIGH,
                ).apply {
                    description = context.getString(R.string.device_lock_channel_description)
                },
            )
        }
        val builder = Notification.Builder(context, channelId)
            .setSmallIcon(R.drawable.ic_stat_vidi)
            .setContentTitle(context.getString(R.string.device_locked_title))
            .setContentText(message ?: context.getString(R.string.device_locked_fallback))
            .setPriority(Notification.PRIORITY_HIGH)
            .setCategory(Notification.CATEGORY_ALARM)
            .setContentIntent(fullScreenPendingIntent)
            .setFullScreenIntent(fullScreenPendingIntent, true)
            .setAutoCancel(false)
            .setOngoing(true)
        LockExpiryPolicy.remainingMillis(until)?.let(builder::setTimeoutAfter)
        manager.notify(REMOTE_LOCK_ID, builder.build())
    }

    fun cancel(context: Context) {
        val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        manager.cancel(REMOTE_LOCK_ID)
    }
}
