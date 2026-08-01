package com.vidi.android.worker

import android.app.AppOpsManager
import android.content.Context
import android.content.Intent
import android.os.Process
import android.net.Uri
import android.provider.Settings

internal object UsageAccessPolicy {
    fun state(mode: Int?): String = when (mode) {
        AppOpsManager.MODE_ALLOWED -> "allowed"
        AppOpsManager.MODE_DEFAULT,
        AppOpsManager.MODE_IGNORED,
        AppOpsManager.MODE_ERRORED,
        -> "denied"
        else -> "unknown"
    }

    fun settingsIntent(context: Context): Intent {
        val appScoped = Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS).apply {
            data = Uri.parse("package:${context.packageName}")
        }
        return if (appScoped.resolveActivity(context.packageManager) != null) {
            appScoped
        } else {
            Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS)
        }
    }
}

internal class UsageAccessChecker(
    private val context: Context,
) {
    fun state(): String = try {
        val appOps = context.getSystemService(Context.APP_OPS_SERVICE) as AppOpsManager
        @Suppress("DEPRECATION")
        val mode = appOps.checkOpNoThrow(
            AppOpsManager.OPSTR_GET_USAGE_STATS,
            Process.myUid(),
            context.packageName,
        )
        UsageAccessPolicy.state(mode)
    } catch (_: RuntimeException) {
        "unknown"
    }
}
