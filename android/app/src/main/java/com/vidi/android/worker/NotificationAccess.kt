package com.vidi.android.worker

import android.app.NotificationManager
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.provider.Settings

internal object NotificationAccessPolicy {
    const val ALLOWED = "allowed"
    const val DENIED = "denied"
    const val UNKNOWN = "unknown"

    fun state(enabled: Boolean): String = if (enabled) ALLOWED else DENIED

    fun settingsIntent(context: Context): Intent {
        val component = ComponentName(
            context,
            VidiNotificationListenerService::class.java,
        )
        val detail = Intent(Settings.ACTION_NOTIFICATION_LISTENER_DETAIL_SETTINGS).apply {
            putExtra(
                Settings.EXTRA_NOTIFICATION_LISTENER_COMPONENT_NAME,
                component.flattenToString(),
            )
        }
        return if (detail.resolveActivity(context.packageManager) != null) {
            detail
        } else {
            Intent(Settings.ACTION_NOTIFICATION_LISTENER_SETTINGS)
        }
    }
}

internal class NotificationAccessChecker(
    private val context: Context,
) {
    fun state(): String {
        return try {
            val notificationManager = context.getSystemService(NotificationManager::class.java)
                ?: return NotificationAccessPolicy.UNKNOWN
            val component = ComponentName(
                context,
                VidiNotificationListenerService::class.java,
            )
            NotificationAccessPolicy.state(
                notificationManager.isNotificationListenerAccessGranted(component),
            )
        } catch (_: RuntimeException) {
            NotificationAccessPolicy.UNKNOWN
        }
    }

    fun isEnabled(): Boolean = state() == NotificationAccessPolicy.ALLOWED
}
