package com.vidi.android.worker

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test

class MonitoringShutdownTest {
    @Test
    fun unenrollmentClearsIdentityCancelsHeartbeatAndStopsVpn() = runBlocking {
        val actions = mutableListOf<String>()
        val shutdown = MonitoringShutdown(
            clearIdentity = { actions += "clear_identity" },
            cancelHeartbeatWork = { actions += "cancel_heartbeat" },
            stopVpn = { actions += "stop_vpn" },
        )

        shutdown.run()

        assertEquals(
            listOf("clear_identity", "cancel_heartbeat", "stop_vpn"),
            actions,
        )
    }
}
