package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Test

class VpnRevokeOrderingTest {
    @Test
    fun recoveryIsPendingBeforeHeartbeatAndRepairNotification() {
        val actions = mutableListOf<String>()

        runVpnRevokeActions(
            stopVpn = { actions += "stop" },
            scheduleHeartbeat = { actions += "heartbeat" },
            scheduleRecovery = { actions += "recovery" },
            showRepairNotification = { actions += "notify" },
        )

        assertEquals(listOf("stop", "recovery", "heartbeat", "notify"), actions)
    }
}
