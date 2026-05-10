package com.vidi.android.worker

import android.content.Intent
import android.util.Log
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockActivity
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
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
            deviceStore.saveLockState(until ?: "indefinite", imageUrl)
            
            // Start LockActivity
            val intent = Intent(applicationContext, LockActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
                putExtra("until", until)
                putExtra("message", customMsg)
                putExtra("image_url", imageUrl)
            }
            startActivity(intent)
        }
    }

    private fun handleUnlock() {
        val deviceStore = DeviceStore(applicationContext)
        scope.launch {
            deviceStore.clearLockState()
            // Send broadcast to close LockActivity if it's open
            val intent = Intent("com.vidi.android.UNLOCK")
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
}
