package com.vidi.android.worker

import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.provider.Settings

internal object AccessibilityAccess {
    private fun preferences(context: Context) =
        context.getSharedPreferences("accessibility_setup", Context.MODE_PRIVATE)

    fun presented(context: Context) {
        preferences(context).edit().putBoolean("presented", true).apply()
    }

    fun state(context: Context): String = try {
        val component = ComponentName(context, VidiAccessibilityService::class.java)
        val enabled = Settings.Secure.getString(
            context.contentResolver, Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES,
        ).orEmpty().split(':').any { ComponentName.unflattenFromString(it) == component }
        when {
            enabled -> "enabled"
            preferences(context).getBoolean("presented", false) -> "disabled"
            else -> "not_setup"
        }
    } catch (_: RuntimeException) {
        "unknown"
    }

    fun settingsIntent(consented: Boolean): Intent? =
        if (consented) Intent(Settings.ACTION_ACCESSIBILITY_SETTINGS) else null
}
