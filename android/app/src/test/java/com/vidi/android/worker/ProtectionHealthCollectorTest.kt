package com.vidi.android.worker

import android.app.AppOpsManager
import org.junit.Assert.assertEquals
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
