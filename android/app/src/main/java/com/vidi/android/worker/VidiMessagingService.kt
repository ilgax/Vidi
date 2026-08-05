package com.vidi.android.worker

import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.runBlocking

/**
 * Firebase message receiver.
 *
 * Security model: FCM data messages are NOT authenticated, so this service
 * never applies lock / unlock / screen-time state from push content. All
 * authoritative state is delivered only through the authenticated checkin
 * (heartbeat) response, keyed on the device's signed HMAC token.
 *
 * Push is used purely as a low-latency nudge ("go check in now") — the
 * device then pulls the real state over the authenticated channel.
 */
class VidiMessagingService : FirebaseMessagingService() {

    override fun onMessageReceived(message: RemoteMessage) {
        super.onMessageReceived(message)
        // All actions are treated as a check-in nudge — see class doc above.
        triggerImmediateCheckin()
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
