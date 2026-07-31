package com.vidi.android.worker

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
}
