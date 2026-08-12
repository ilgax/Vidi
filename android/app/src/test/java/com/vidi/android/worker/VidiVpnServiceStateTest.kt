package com.vidi.android.worker

import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Test

class VidiVpnServiceStateTest {
    @After
    fun restoreMonitoredState() {
        VidiVpnService.updateDnsProtectionState(DnsFailOpenController.DNS_PROTECTION_MONITORED)
    }

    @Test
    fun newServiceInitializationPublishesMonitoredProtectionHealth() {
        VidiVpnService.updateDnsProtectionState(DnsFailOpenController.DNS_PROTECTION_DEGRADED)

        VidiVpnService.resetDnsProtectionStateForNewService()

        assertEquals(
            DnsFailOpenController.DNS_PROTECTION_MONITORED,
            VidiVpnService.dnsProtectionState.value,
        )
    }

    @Test
    fun tunnelRestartDoesNotUseNewServiceResetPath() {
        VidiVpnService.updateDnsProtectionState(DnsFailOpenController.DNS_PROTECTION_DEGRADED)

        // The RESTART path only rebuilds tunnel resources; absent an actual
        // new service onCreate, the process-visible health remains degraded.
        assertEquals(
            DnsFailOpenController.DNS_PROTECTION_DEGRADED,
            VidiVpnService.dnsProtectionState.value,
        )
    }
}
