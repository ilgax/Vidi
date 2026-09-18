package com.vidi.android.worker

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test

class MonitoringShutdownTest {
    @Test
    fun authoritativeUnenrollmentReleasesSecureLockBeforeErasingIdentityAndWork() = runBlocking {
        val actions = mutableListOf<String>()
        val shutdown = MonitoringShutdown(
            releaseSecureLock = { actions += "release_secure_lock" },
            clearIdentity = { actions += "clear_identity" },
            cancelHeartbeatWork = { actions += "cancel_heartbeat" },
            stopVpn = { actions += "stop_vpn" },
        )

        shutdown.run()

        assertEquals(
            listOf("release_secure_lock", "clear_identity", "cancel_heartbeat", "stop_vpn"),
            actions,
        )
    }
}
