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
            clearMediaActivity = { actions += "clear_media_activity" },
            cancelHeartbeatWork = { actions += "cancel_heartbeat" },
            stopVpn = { actions += "stop_vpn" },
        )

        shutdown.run()

        assertEquals(
            listOf(
                "release_secure_lock",
                "clear_identity",
                "clear_media_activity",
                "cancel_heartbeat",
                "stop_vpn",
            ),
            actions,
        )
    }
}
