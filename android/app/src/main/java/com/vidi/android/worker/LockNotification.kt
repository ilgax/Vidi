package com.vidi.android.worker

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import com.vidi.android.ui.LockActivity
import com.vidi.android.ui.LockExpiryPolicy

internal object LockNotification {
    const val REMOTE_LOCK_ID = 1001
    const val VPN_REVOKE_LOCK_ID = 99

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
                    "Device Lock",
                    NotificationManager.IMPORTANCE_HIGH,
                ).apply { description = "Remote device lock notifications" },
            )
        }
        val builder = Notification.Builder(context, channelId)
            .setSmallIcon(android.R.drawable.ic_lock_lock)
            .setContentTitle("Device Locked")
            .setContentText(message ?: "Your device has been locked by your teacher.")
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
        manager.cancel(VPN_REVOKE_LOCK_ID)
    }
}
