package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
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

    @Test fun runtimeConstructionWithoutLeasesNeverStartsForegroundPolling() {
        val actions = mutableListOf<String>()
        EnforcementClients({ actions += "start" }, { actions += "stop" })

        assertFalse(
            needsUsageStatsForegroundTracking(
                vpnMonitoring = false,
                accessibilityConnected = false,
                appBlockPolicyActive = false,
            ),
        )
        assertEquals(emptyList<String>(), actions)
    }

    @Test fun foregroundTrackingRequiresVpnOrAccessibilityFallback() {
        assertTrue(
            needsUsageStatsForegroundTracking(
                vpnMonitoring = true,
                accessibilityConnected = true,
                appBlockPolicyActive = false,
            ),
        )
        assertTrue(
            needsUsageStatsForegroundTracking(
                vpnMonitoring = false,
                accessibilityConnected = false,
                appBlockPolicyActive = true,
            ),
        )
        // Event-driven Accessibility already satisfies blocking.
        assertFalse(
            needsUsageStatsForegroundTracking(
                vpnMonitoring = false,
                accessibilityConnected = true,
                appBlockPolicyActive = true,
            ),
        )
        assertFalse(
            needsUsageStatsForegroundTracking(
                vpnMonitoring = false,
                accessibilityConnected = false,
                appBlockPolicyActive = false,
            ),
        )
    }

    @Test fun vpnMonitoringStartsTrackingAndLastConsumerStopsIt() {
        val actions = mutableListOf<String>()
        val tracking = EnforcementClients({ actions += "start" }, { actions += "stop" })

        tracking.set(
            "usage_stats",
            needsUsageStatsForegroundTracking(vpnMonitoring = true, accessibilityConnected = false, appBlockPolicyActive = false),
        )
        tracking.set(
            "usage_stats",
            needsUsageStatsForegroundTracking(vpnMonitoring = true, accessibilityConnected = true, appBlockPolicyActive = false),
        )
        assertEquals(listOf("start"), actions)

        tracking.set(
            "usage_stats",
            needsUsageStatsForegroundTracking(vpnMonitoring = false, accessibilityConnected = true, appBlockPolicyActive = false),
        )
        assertEquals(listOf("start", "stop"), actions)
    }

    @Test fun vpnRestartDoesNotCreateDuplicateTrackerLoops() {
        val actions = mutableListOf<String>()
        val tracking = EnforcementClients({ actions += "start" }, { actions += "stop" })

        tracking.set("usage_stats", true)
        tracking.set("usage_stats", true)
        tracking.set("usage_stats", false)
        tracking.set("usage_stats", true)

        assertEquals(listOf("start", "stop", "start"), actions)
    }

    @Test fun accessibilityLossWithActivePolicyActivatesUsageStatsFallbackPromptly() {
        val actions = mutableListOf<String>()
        val tracking = EnforcementClients({ actions += "start" }, { actions += "stop" })

        tracking.set(
            "usage_stats",
            needsUsageStatsForegroundTracking(vpnMonitoring = false, accessibilityConnected = false, appBlockPolicyActive = true),
        )
        assertEquals(listOf("start"), actions)

        // Accessibility restored: event-driven blocking resumes and polling stops.
        tracking.set(
            "usage_stats",
            needsUsageStatsForegroundTracking(vpnMonitoring = false, accessibilityConnected = true, appBlockPolicyActive = true),
        )
        assertEquals(listOf("start", "stop"), actions)
    }
}
