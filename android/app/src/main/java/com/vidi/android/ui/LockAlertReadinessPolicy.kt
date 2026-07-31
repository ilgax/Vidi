package com.vidi.android.ui

object LockAlertReadinessPolicy {
    fun requiresNotificationPermission(
        sdkInt: Int,
        notificationPermissionGranted: Boolean,
    ): Boolean = sdkInt >= 33 && !notificationPermissionGranted

    fun isReady(
        sdkInt: Int,
        notificationPermissionGranted: Boolean,
        fullScreenIntentAllowed: Boolean,
    ): Boolean =
        !requiresNotificationPermission(sdkInt, notificationPermissionGranted) &&
            !FullScreenIntentPolicy.requiresSettingsPrompt(sdkInt, fullScreenIntentAllowed)
}
