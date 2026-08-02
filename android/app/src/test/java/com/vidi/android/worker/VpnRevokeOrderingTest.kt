package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Test

class VpnRevokeOrderingTest {
    @Test
    fun stopPrecedesHeartbeatAndRepairNotification() {
        val actions = mutableListOf<String>()

        runVpnRevokeActions(
            stopVpn = { actions += "stop" },
            scheduleHeartbeat = { actions += "heartbeat" },
            showRepairNotification = { actions += "notify" },
        )

        assertEquals(listOf("stop", "heartbeat", "notify"), actions)
    }
}
