package com.vidi.android.worker

import android.app.AppOpsManager
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.api.ProtectionHealthBody
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ProtectionHealthCollectorTest {
    @Test
    fun notificationPermissionUsesApiLevel() {
        assertEquals(
            "not_required",
            ProtectionHealthCollector.notificationState(32, granted = false),
        )
        assertEquals(
            "denied",
            ProtectionHealthCollector.notificationState(33, granted = false),
        )
        assertEquals(
            "allowed",
            ProtectionHealthCollector.notificationState(35, granted = true),
        )
    }

    @Test
    fun notificationAccessMapsToHealthyOrMissingCapability() {
        assertEquals(
            "allowed",
            ProtectionHealthCollector.notificationAccessState(enabled = true),
        )
        assertEquals(
            "denied",
            ProtectionHealthCollector.notificationAccessState(enabled = false),
        )
        assertEquals("allowed", NotificationAccessPolicy.state(enabled = true))
        assertEquals("denied", NotificationAccessPolicy.state(enabled = false))
    }

    @Test
    fun androidProfileCountProviderReportsValidCountsAndUnknownFailures() {
        assertEquals(
            1,
            ProtectionHealthCollector.androidProfileCountOrUnknown { 1 },
        )
        assertEquals(
            2,
            ProtectionHealthCollector.androidProfileCountOrUnknown { 2 },
        )
        assertNull(ProtectionHealthCollector.androidProfileCountOrUnknown { 0 })
        assertNull(
            ProtectionHealthCollector.androidProfileCountOrUnknown {
                throw IllegalStateException("profile enumeration failed")
            },
        )
    }

    @Test
    fun checkinSerializationIncludesAndroidProfileCount() {
        val body = CheckinRequestBody(
            protection_health = ProtectionHealthBody(
                vpn = "active",
                device_admin = "active",
                notifications = "allowed",
                full_screen_intent = "allowed",
                private_dns = "off",
                android_profile_count = 1,
            ),
        )
        val encoded = Json { encodeDefaults = true }.encodeToString(body)

        assertTrue(encoded.contains("\"android_profile_count\":1"))
    }

    @Test
    fun checkinSerializationIncludesNotificationAccessCapability() {
        val body = CheckinRequestBody(
            protection_health = ProtectionHealthBody(
                vpn = "active",
                device_admin = "active",
                notifications = "allowed",
                full_screen_intent = "allowed",
                private_dns = "off",
                notification_access = NotificationAccessPolicy.ALLOWED,
            ),
        )
        val encoded = Json { encodeDefaults = true }.encodeToString(body)

        assertTrue(encoded.contains("\"notification_access\":\"allowed\""))
    }

    @Test
    fun checkinSerializationIncludesCoarseDnsDegradedDiagnostics() {
        val body = CheckinRequestBody(
            protection_health = ProtectionHealthBody(
                vpn = "active",
                device_admin = "active",
                notifications = "allowed",
                full_screen_intent = "allowed",
                private_dns = "off",
                dns_protection = "degraded",
                dns_protection_degraded_reason = "read_timeout",
                dns_protection_degraded_duration_ms = 600_000L,
            ),
        )
        val encoded = Json { encodeDefaults = true }.encodeToString(body)

        assertTrue(encoded.contains("\"dns_protection\":\"degraded\""))
        assertTrue(encoded.contains("\"dns_protection_degraded_reason\":\"read_timeout\""))
        assertTrue(encoded.contains("\"dns_protection_degraded_duration_ms\":600000"))
    }

    @Test
    fun fullScreenIntentUsesApiLevel() {
        assertEquals(
            "not_required",
            ProtectionHealthCollector.fullScreenIntentState(33, allowed = false),
        )
        assertEquals(
            "denied",
            ProtectionHealthCollector.fullScreenIntentState(34, allowed = false),
        )
        assertEquals(
            "allowed",
            ProtectionHealthCollector.fullScreenIntentState(35, allowed = true),
        )
    }

    @Test
    fun privateDnsRecognizesEverySupportedMode() {
        assertEquals("off", ProtectionHealthCollector.privateDnsState("off"))
        assertEquals(
            "opportunistic",
            ProtectionHealthCollector.privateDnsState("opportunistic"),
        )
        assertEquals("hostname", ProtectionHealthCollector.privateDnsState("hostname"))
        assertEquals("unknown", ProtectionHealthCollector.privateDnsState(null))
        assertEquals("unknown", ProtectionHealthCollector.privateDnsState("unexpected"))
    }

    @Test
    fun usageAccessReportsAllowedDeniedAndUnknownWithoutRuntimePermissionSemantics() {
        assertEquals("allowed", UsageAccessPolicy.state(AppOpsManager.MODE_ALLOWED))
        assertEquals("denied", UsageAccessPolicy.state(AppOpsManager.MODE_DEFAULT))
        assertEquals("denied", UsageAccessPolicy.state(AppOpsManager.MODE_IGNORED))
        assertEquals("denied", UsageAccessPolicy.state(AppOpsManager.MODE_ERRORED))
        assertEquals("unknown", UsageAccessPolicy.state(null))
        assertEquals("unknown", UsageAccessPolicy.state(Int.MIN_VALUE))
    }

    @Test
    fun devModeActiveReportsVpnActiveEvenWhenTunnelIsDown() {
        assertEquals("active", ProtectionHealthCollector.vpnState(devModeActive = true, vpnActive = false))
    }

    @Test
    fun vpnStateReflectsRealTunnelWhenDevModeInactive() {
        assertEquals("inactive", ProtectionHealthCollector.vpnState(devModeActive = false, vpnActive = false))
        assertEquals("active", ProtectionHealthCollector.vpnState(devModeActive = false, vpnActive = true))
    }
}
