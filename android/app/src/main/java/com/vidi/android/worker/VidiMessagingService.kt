package com.vidi.android.worker

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.util.Log
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockActivity
import com.vidi.android.ui.LockExpiryPolicy
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch

class VidiMessagingService : FirebaseMessagingService() {

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    override fun onMessageReceived(message: RemoteMessage) {
        super.onMessageReceived(message)
        Log.d("VidiFCM", "Message received: ${message.data}")

        val action = message.data["action"]
        val until = message.data["until"]
        val customMsg = message.data["message"]
        val imageUrl = message.data["image_url"]

        when (action) {
            "lock" -> handleLock(until, customMsg, imageUrl)
            "unlock" -> handleUnlock()
            "checkin" -> triggerImmediateCheckin()
        }
    }

    private fun handleLock(until: String?, customMsg: String?, imageUrl: String?) {
        val deviceStore = DeviceStore(applicationContext)
        scope.launch {
            deviceStore.saveLockState(until ?: "indefinite", imageUrl, customMsg)

            // On Android 10+ (API 29+), background startActivity() is blocked by the OS.
            // The approved pattern is to post a high-priority notification with a
            // fullScreenIntent, which the OS promotes to a foreground activity.
            val lockIntent = Intent(applicationContext, LockActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_SINGLE_TOP)
                putExtra("until", until)
                putExtra("message", customMsg)
                putExtra("image_url", imageUrl)
            }
            val fullScreenPendingIntent = PendingIntent.getActivity(
                applicationContext,
                0,
                lockIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE
            )

            val channelId = "vidi_lock_channel"
            val nm = applicationContext.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            if (nm.getNotificationChannel(channelId) == null) {
                val channel = NotificationChannel(
                    channelId,
                    "Device Lock",
                    NotificationManager.IMPORTANCE_HIGH
                ).apply { description = "Remote device lock notifications" }
                nm.createNotificationChannel(channel)
            }

            val notificationBuilder = Notification.Builder(applicationContext, channelId)
                .setSmallIcon(android.R.drawable.ic_lock_lock)
                .setContentTitle("Device Locked")
                .setContentText(customMsg ?: "Your device has been locked by your teacher.")
                .setPriority(Notification.PRIORITY_HIGH)
                .setCategory(Notification.CATEGORY_ALARM)
                .setFullScreenIntent(fullScreenPendingIntent, true)
                .setAutoCancel(false)
                .setOngoing(true)

            LockExpiryPolicy.remainingMillis(until)?.let { remainingMillis ->
                notificationBuilder.setTimeoutAfter(remainingMillis)
            }

            nm.notify(LockNotification.REMOTE_LOCK_ID, notificationBuilder.build())
        }
    }

    private fun handleUnlock() {
        val deviceStore = DeviceStore(applicationContext)
        scope.launch {
            deviceStore.clearLockState()
            LockNotification.cancel(applicationContext)
            // Send explicit broadcast to own package to close LockActivity
            val intent = Intent("com.vidi.android.UNLOCK").apply {
                setPackage(packageName)
            }
            sendBroadcast(intent)
        }
    }

    private fun triggerImmediateCheckin() {
        HeartbeatWorker.triggerNow(applicationContext)
    }

    override fun onNewToken(token: String) {
        super.onNewToken(token)
        val deviceStore = DeviceStore(applicationContext)
        scope.launch {
            deviceStore.savePushToken(token)
        }
    }

    override fun onDestroy() {
        scope.cancel()
        super.onDestroy()
    }
}
