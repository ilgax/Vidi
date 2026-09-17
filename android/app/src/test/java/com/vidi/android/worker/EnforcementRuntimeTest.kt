package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Test

class EnforcementRuntimeTest {
    @Test fun repeatedStartsAndVpnRestartHaveOneOwner() {
        val actions = mutableListOf<String>()
        val clients = EnforcementClients({ actions += "start" }, { actions += "stop" })
        clients.set("vpn", true)
        clients.set("vpn", true)
        clients.set("vpn", false)
        clients.set("vpn", true)
        assertEquals(listOf("start", "stop", "start"), actions)
    }

    @Test fun independentProducerSurvivesVpnShutdown() {
        val actions = mutableListOf<String>()
        val clients = EnforcementClients({ actions += "start" }, { actions += "stop" })
        clients.set("vpn", true)
        clients.set("accessibility", true)
        clients.set("vpn", false)
        clients.set("vpn", true)
        assertEquals(listOf("start"), actions)
        clients.set("accessibility", false)
        clients.set("vpn", false)
        assertEquals(listOf("start", "stop"), actions)
    }
}
