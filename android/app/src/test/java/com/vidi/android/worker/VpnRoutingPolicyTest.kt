package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Test

class VpnRoutingPolicyTest {
    @Test
    fun routesOnlyVirtualDnsResolver() {
        assertEquals(
            listOf(VpnRouteSpec(VpnRoutingPolicy.DNS_ADDRESS, 32)),
            VpnRoutingPolicy.routes,
        )
        assertFalse(VpnRoutingPolicy.routes.any { it.prefixLength == 0 })
    }

    @Test
    fun ipv6RoutesIncludeVirtualDnsResolver() {
        assertEquals(
            listOf(VpnRouteSpec(VpnRoutingPolicy.DNS_ADDRESS_V6, 128)),
            VpnRoutingPolicy.routesV6,
        )
        assertFalse(VpnRoutingPolicy.routesV6.any { it.prefixLength == 0 })
    }

    @Test
    fun ipv6AddressesAreConfigured() {
        assertNotNull(VpnRoutingPolicy.CLIENT_ADDRESS_V6)
        assertNotNull(VpnRoutingPolicy.DNS_ADDRESS_V6)
    }
}
