package com.vidi.android.ui

internal object FullScreenIntentPolicy {
    private const val FULL_SCREEN_INTENT_SETTINGS_SDK = 34

    fun requiresSettingsPrompt(sdkInt: Int, canUseFullScreenIntent: Boolean): Boolean =
        sdkInt >= FULL_SCREEN_INTENT_SETTINGS_SDK && !canUseFullScreenIntent
}
