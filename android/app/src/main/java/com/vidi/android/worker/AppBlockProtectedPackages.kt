package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.provider.Settings

internal object AppBlockProtectedPackages {
    private val fixedPackages = setOf(
        "android",
        "com.android.systemui",
        "com.android.settings",
        "com.android.permissioncontroller",
        "com.google.android.permissioncontroller",
        "com.android.packageinstaller",
        "com.google.android.packageinstaller",
        "com.android.recovery",
    )

    fun resolve(context: Context): Set<String> {
        val packages = fixedPackages.toMutableSet().apply { add(context.packageName) }
        val packageManager = context.packageManager
        val homeIntent = Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME)
        packageManager.resolveActivity(homeIntent, 0)?.activityInfo?.packageName?.let(packages::add)
        packageManager.queryIntentActivities(homeIntent, 0)
            .mapNotNull { it.activityInfo?.packageName }
            .forEach(packages::add)
        recoveryIntents(context).forEach { intent ->
            packageManager.resolveActivity(intent, 0)?.activityInfo?.packageName?.let(packages::add)
            packageManager.queryIntentActivities(intent, 0)
                .mapNotNull { it.activityInfo?.packageName }
                .forEach(packages::add)
        }
        return packages
    }

    private fun recoveryIntents(context: Context): List<Intent> = listOf(
        Intent(Settings.ACTION_SETTINGS),
        Intent(Settings.ACTION_USAGE_ACCESS_SETTINGS),
        Intent(Settings.ACTION_MANAGE_OVERLAY_PERMISSION).setData(
            Uri.parse("package:${context.packageName}"),
        ),
        Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS).setData(
            Uri.parse("package:${context.packageName}"),
        ),
    )

    fun isProtected(packageName: String, protectedPackages: Set<String>): Boolean =
        packageName in protectedPackages
}
