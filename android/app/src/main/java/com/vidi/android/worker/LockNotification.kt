package com.vidi.android.worker

import android.app.NotificationManager
import android.content.Context

internal object LockNotification {
    const val REMOTE_LOCK_ID = 1001
    const val VPN_REVOKE_LOCK_ID = 99

    fun cancel(context: Context) {
        val manager = context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
        manager.cancel(REMOTE_LOCK_ID)
        manager.cancel(VPN_REVOKE_LOCK_ID)
    }
}
