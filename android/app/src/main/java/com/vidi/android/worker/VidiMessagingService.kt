package com.vidi.android.worker

import android.content.Intent
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import com.vidi.android.data.api.DesiredLockState
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking

class VidiMessagingService : FirebaseMessagingService() {

    override fun onMessageReceived(message: RemoteMessage) {
        super.onMessageReceived(message)
        val action = message.data["action"]
        val until = message.data["until"]
        val customMsg = message.data["message"]
        val imageUrl = message.data["image_url"]
        val revision = message.data["revision"]?.toLongOrNull()

        when (action) {
            "lock" -> runBlocking(Dispatchers.IO) {
                handleLock(until, customMsg, imageUrl, revision)
            }
            "unlock" -> runBlocking(Dispatchers.IO) {
                handleUnlock(revision)
            }
            "checkin" -> triggerImmediateCheckin()
            "screen_time_request" -> runBlocking(Dispatchers.IO) {
                ScreenTimeRequestParser.fromFirebase(message.data)?.let { request ->
                    ScreenTimeRequestScheduler.enqueue(applicationContext, request)
                }
            }
        }
    }

    private suspend fun handleLock(
        until: String?,
        customMsg: String?,
        imageUrl: String?,
        revision: Long?,
    ) {
        val deviceStore = DeviceStore(applicationContext)
        val reconciler = LockStateReconciler(deviceStore)
        val result = reconciler.applyFirebase(
            DesiredLockState(
                revision = revision ?: reconciler.nextLegacyRevision(),
                locked_until = until ?: "indefinite",
                message = customMsg,
                image_url = imageUrl,
            ),
        )
        if (result.applied && result.locked) {
            LockNotification.show(
                applicationContext,
                result.until,
                result.message,
                result.imageUrl,
            )
        }
    }

    private suspend fun handleUnlock(revision: Long?) {
        val deviceStore = DeviceStore(applicationContext)
        val reconciler = LockStateReconciler(deviceStore)
        val result = reconciler.applyFirebase(
            DesiredLockState(
                revision = revision ?: reconciler.nextLegacyRevision(),
                locked_until = null,
            ),
        )
        if (!result.applied) return
        LockNotification.cancel(applicationContext)
        // Send explicit broadcast to own package to close LockActivity
        val intent = Intent("com.vidi.android.UNLOCK").apply {
            setPackage(packageName)
        }
        sendBroadcast(intent)
    }

    private fun triggerImmediateCheckin() {
        HeartbeatWorker.triggerNow(applicationContext)
    }

    override fun onNewToken(token: String) {
        super.onNewToken(token)
        val deviceStore = DeviceStore(applicationContext)
        runBlocking(Dispatchers.IO) {
            deviceStore.savePushToken(token)
        }
        HeartbeatWorker.triggerNow(applicationContext)
    }
}
