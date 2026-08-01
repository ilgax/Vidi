package com.vidi.android.worker

import android.Manifest
import android.app.NotificationManager
import android.app.admin.DevicePolicyManager
import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.provider.Settings
import androidx.core.content.ContextCompat
import com.vidi.android.data.api.ProtectionHealthBody

internal class ProtectionHealthCollector(
    private val context: Context,
    private val sdkInt: Int = Build.VERSION.SDK_INT,
    private val vpnActive: () -> Boolean = { VidiVpnService.connectionState.value },
    private val usageAccess: () -> String = { UsageAccessChecker(context).state() },
) {
    fun collect(): ProtectionHealthBody {
        val devicePolicyManager =
            context.getSystemService(Context.DEVICE_POLICY_SERVICE) as DevicePolicyManager
        val admin = ComponentName(context, VidiAdminReceiver::class.java)
        return ProtectionHealthBody(
            vpn = if (vpnActive()) "active" else "inactive",
            device_admin = if (devicePolicyManager.isAdminActive(admin)) "active" else "inactive",
            notifications = notificationState(
                sdkInt,
                ContextCompat.checkSelfPermission(
                    context,
                    Manifest.permission.POST_NOTIFICATIONS,
                ) == PackageManager.PERMISSION_GRANTED,
            ),
            full_screen_intent = fullScreenIntentState(
                sdkInt,
                if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                    context.getSystemService(NotificationManager::class.java)
                        .canUseFullScreenIntent()
                } else {
                    true
                },
            ),
            private_dns = privateDnsState(
                Settings.Global.getString(context.contentResolver, PRIVATE_DNS_MODE_KEY),
            ),
            usage_access = usageAccess(),
        )
    }

    companion object {
        private const val PRIVATE_DNS_MODE_KEY = "private_dns_mode"

        internal fun notificationState(sdkInt: Int, granted: Boolean): String =
            if (sdkInt < Build.VERSION_CODES.TIRAMISU) {
                "not_required"
            } else if (granted) {
                "allowed"
            } else {
                "denied"
            }

        internal fun fullScreenIntentState(sdkInt: Int, allowed: Boolean): String =
            if (sdkInt < Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                "not_required"
            } else if (allowed) {
                "allowed"
            } else {
                "denied"
            }

        internal fun privateDnsState(value: String?): String =
            when (value) {
                "off" -> "off"
                "opportunistic" -> "opportunistic"
                "hostname" -> "hostname"
                else -> "unknown"
            }
    }
}
