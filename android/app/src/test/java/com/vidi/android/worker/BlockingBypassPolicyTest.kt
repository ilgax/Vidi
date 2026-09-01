package com.vidi.android.worker

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class BlockingBypassPolicyTest {
    @Test
    fun oneBypassStateControlsBothLocalEnforcementDecisions() {
        val blockedDecision = AppBlockDecision(blocked = true, reason = "always_blocked")
        val bypassBlocking = true

        assertFalse(
            BlockingBypassPolicy.finalAppBlockDecision(blockedDecision, bypassBlocking).blocked,
        )
        assertFalse(
            BlockingBypassPolicy.shouldSuppressNotification(true, bypassBlocking),
        )

        val enforcementEnabled = false
        assertTrue(
            BlockingBypassPolicy.finalAppBlockDecision(blockedDecision, enforcementEnabled).blocked,
        )
        assertTrue(
            BlockingBypassPolicy.shouldSuppressNotification(true, enforcementEnabled),
        )
    }
}
