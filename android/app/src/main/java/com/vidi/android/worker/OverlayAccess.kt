package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings

internal object OverlayAccessPolicy {
    fun state(allowed: Boolean): String = if (allowed) "allowed" else "denied"

    fun settingsIntent(context: Context): Intent = Intent(
        Settings.ACTION_MANAGE_OVERLAY_PERMISSION,
        Uri.parse("package:${context.packageName}"),
    ).let { scoped ->
        if (scoped.resolveActivity(context.packageManager) != null) scoped
        else Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION)
    }
}

internal class OverlayAccessChecker(private val context: Context) {
    fun state(): String = OverlayAccessPolicy.state(Settings.canDrawOverlays(context))
}
