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
        // FCM invokes this on its worker thread. Stay inside that callback for
        // at most four seconds; no WorkManager job inherits its FGS exemption.
        runBlocking {
            val action = message.data["action"]
            if (action == "app_access_checkin") {
                AppAccessNotifications.receive(applicationContext)
                return@runBlocking
            }
            if (action == DnsRetryNudge.ACTION) {
                DnsRetryNudge.receive(applicationContext, action)
                return@runBlocking
            }
            VpnRecoveryNudge.receive(applicationContext, action,
                message.priority == RemoteMessage.PRIORITY_HIGH)
        }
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
