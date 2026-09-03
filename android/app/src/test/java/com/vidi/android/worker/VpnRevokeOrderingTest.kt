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

    @Test
    fun recoverableRevokeDoesNotStopTheService() {
        val actions = mutableListOf<String>()

        runVpnRevokeActions(
            stopVpn = { actions += "tunnel-stop" },
            scheduleHeartbeat = { actions += "heartbeat" },
            scheduleRecovery = { actions += "recovery" },
            showRepairNotification = { actions += "notify" },
            finalShutdown = false,
            stopService = { actions += "service-stop" },
        )

        assertEquals(
            listOf("tunnel-stop", "recovery", "heartbeat", "notify"),
            actions,
        )
    }

    @Test
    fun finalRevokeStopsTheServiceAfterTheTunnel() {
        val actions = mutableListOf<String>()

        runVpnRevokeActions(
            stopVpn = { actions += "tunnel-stop" },
            scheduleHeartbeat = { actions += "heartbeat" },
            scheduleRecovery = { actions += "recovery" },
            showRepairNotification = { actions += "notify" },
            finalShutdown = true,
            stopService = { actions += "service-stop" },
        )

        assertEquals(listOf("tunnel-stop", "service-stop"), actions)
    }
}
