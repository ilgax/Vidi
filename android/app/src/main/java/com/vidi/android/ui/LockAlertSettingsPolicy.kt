package com.vidi.android.ui

import android.provider.Settings

data class LockAlertSettingsRequest(
    val action: String,
    val extras: Map<String, String> = emptyMap(),
    val dataUri: String? = null,
)

object LockAlertSettingsPolicy {
    fun notification(packageName: String): LockAlertSettingsRequest =
        LockAlertSettingsRequest(
            action = Settings.ACTION_APP_NOTIFICATION_SETTINGS,
            extras = mapOf(Settings.EXTRA_APP_PACKAGE to packageName),
        )

    fun fullScreenIntent(packageName: String): LockAlertSettingsRequest =
        LockAlertSettingsRequest(
            action = Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT,
            dataUri = "package:$packageName",
        )
}
