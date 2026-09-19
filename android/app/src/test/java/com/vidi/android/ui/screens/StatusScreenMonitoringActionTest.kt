package com.vidi.android.ui.screens

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

class StatusScreenMonitoringActionTest {
    @Test
    fun activeMonitoringHidesTheStartAction() {
        assertFalse(shouldShowMonitoringAction(isEnrolled = true, vpnConnected = true))
    }

    @Test
    fun enrolledDeviceWithoutVpnShowsTheStartAction() {
        assertTrue(shouldShowMonitoringAction(isEnrolled = true, vpnConnected = false))
    }

    @Test
    fun unenrolledDeviceNeverShowsTheMonitoringAction() {
        assertFalse(shouldShowMonitoringAction(isEnrolled = false, vpnConnected = false))
    }

    @Test
    fun degradedDnsStatusIsTheOnlyUnhealthyDnsProtectionRow() {
        assertTrue(dnsProtectionDegraded("degraded"))
        assertFalse(dnsProtectionDegraded("active"))
        assertFalse(dnsProtectionDegraded("silent"))
        assertFalse(dnsProtectionDegraded("unknown"))
    }

    @Test
    fun statusScreenExposesTheDnsProtectionRowAndStrings() {
        val statusScreen =
            File("src/main/java/com/vidi/android/ui/screens/StatusScreen.kt").readText()
        assertTrue(
            "status screen must render a DNS protection row",
            statusScreen.contains("R.string.protection_dns"),
        )
        assertTrue(
            "degraded DNS row must explain emergency fallback",
            statusScreen.contains("R.string.dns_protection_degraded_detail"),
        )
        assertTrue(
            "healthy DNS row must explain monitored DNS",
            statusScreen.contains("R.string.dns_protection_monitored_detail"),
        )
        for (path in listOf(
            "src/main/res/values/strings.xml",
            "src/main/res/values-en/strings.xml",
        )) {
            val xml = File(path).readText()
            for (name in listOf(
                "protection_dns",
                "dns_protection_monitored_detail",
                "dns_protection_degraded_detail",
            )) {
                assertTrue("$path must define $name", xml.contains("name=\"$name\""))
            }
        }
    }
}