package com.vidi.android.worker

import android.Manifest
import android.app.NotificationManager
import android.app.admin.DevicePolicyManager
import android.content.ComponentName
import android.content.Context
import android.content.pm.PackageManager
import android.os.Build
import android.os.UserManager
import android.provider.Settings
import androidx.core.content.ContextCompat
import com.vidi.android.data.api.ProtectionHealthBody

internal class ProtectionHealthCollector(
    private val context: Context,
    private val sdkInt: Int = Build.VERSION.SDK_INT,
    private val vpnActive: () -> Boolean = { VidiVpnService.connectionState.value },
    private val usageAccess: () -> String = { UsageAccessChecker(context).state() },
    private val devModeActive: () -> Boolean = { devModeOverride },
    private val dnsProtection: () -> String = { VidiVpnService.dnsProtectionState.value },
    private val dnsProtectionDiagnostics: () -> DnsCircuitBreaker.Diagnostics = {
        VidiVpnService.dnsProtectionDiagnostics()
    },
    private val notificationAccess: () -> String = { NotificationAccessChecker(context).state() },
    private val androidProfileCountProvider: () -> Int? = { userManagerProfileCount(context) },
) {
    fun collect(): ProtectionHealthBody {
        val dnsDiagnostics = dnsProtectionDiagnostics()
        val devicePolicyManager =
            context.getSystemService(Context.DEVICE_POLICY_SERVICE) as DevicePolicyManager
        val admin = ComponentName(context, VidiAdminReceiver::class.java)
        return ProtectionHealthBody(
            accessibility = AccessibilityAccess.state(context),
            secure_lock = EnforcementRuntime.get(context).lockHealth(),
            vpn = vpnState(devModeActive(), vpnActive()),
            vpn_recovery = VpnResilienceStore.snapshot(context),
            device_admin = if (devicePolicyManager.isAdminActive(admin)) "active" else "inactive",
            notifications = notificationState(
                sdkInt,
                ContextCompat.checkSelfPermission(
                    context,
                    Manifest.permission.POST_NOTIFICATIONS,
                ) == PackageManager.PERMISSION_GRANTED,
            ),
            notification_access = notificationAccess(),
            android_profile_count = androidProfileCountOrUnknown(androidProfileCountProvider),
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
            overlay_permission = OverlayAccessChecker(context).state(),
            dns_protection = dnsProtection(),
            dns_protection_degraded_reason = dnsDiagnostics.lastEligibleReason
                ?.name
                ?.lowercase()
                ?.takeIf { dnsDiagnostics.state != DnsCircuitBreaker.State.MONITORED },
            dns_protection_degraded_duration_ms = dnsDiagnostics.degradedDurationMs,
        )
    }

    companion object {
        private const val PRIVATE_DNS_MODE_KEY = "private_dns_mode"

        /** Set by the dev portal while dev mode is active so heartbeats report vpn=active. */
        @Volatile
        @JvmField
        var devModeOverride = false

        internal fun vpnState(devModeActive: Boolean, vpnActive: Boolean): String =
            if (devModeActive || vpnActive) "active" else "inactive"

        internal fun notificationState(sdkInt: Int, granted: Boolean): String =
            if (sdkInt < Build.VERSION_CODES.TIRAMISU) {
                "not_required"
            } else if (granted) {
                "allowed"
            } else {
                "denied"
            }

        internal fun notificationAccessState(enabled: Boolean): String =
            NotificationAccessPolicy.state(enabled)

        internal fun androidProfileCountOrUnknown(provider: () -> Int?): Int? =
            runCatching { provider() }
                .getOrNull()
                ?.takeIf { it >= 1 }

        private fun userManagerProfileCount(context: Context): Int? =
            androidProfileCountOrUnknown {
                context.getSystemService(UserManager::class.java)
                    ?.userProfiles
                    ?.size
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
