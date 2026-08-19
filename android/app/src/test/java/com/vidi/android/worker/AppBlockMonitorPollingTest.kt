package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AppBlockMonitorPollingTest {
    @Test
    fun foregroundPollingIs500msWithoutChangingOtherTimingWindows() {
        assertEquals(500L, AppBlockMonitor.POLL_INTERVAL_MS)
        assertEquals(2_000L, AppBlockMonitor.EVENT_LOOKBACK_MS)
        assertEquals(30_000L, AppBlockMonitor.INITIAL_LOOKBACK_MS)
        assertEquals(30_000L, AppBlockMonitor.WAKE_RECHECK_MS)
        assertEquals(30_000L, AppBlockMonitor.QUOTA_FLUSH_INTERVAL_MS)
    }

    @Test
    fun unchangedBlockedStateDoesNotQueueAnotherAttempt() {
        assertTrue(shouldQueueAppBlockAttempt(null, null, "com.example.blocked", "quota"))
        assertFalse(
            shouldQueueAppBlockAttempt(
                "com.example.blocked",
                "quota",
                "com.example.blocked",
                "quota",
            ),
        )
        assertTrue(
            shouldQueueAppBlockAttempt(
                "com.example.blocked",
                "quota",
                "com.example.blocked",
                "schedule",
            ),
        )
    }
}
