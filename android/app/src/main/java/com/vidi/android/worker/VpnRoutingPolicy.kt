package com.vidi.android.worker

internal data class VpnRouteSpec(
    val address: String,
    val prefixLength: Int,
)

internal object VpnRoutingPolicy {
    const val CLIENT_ADDRESS = "10.0.0.2"
    const val DNS_ADDRESS = "10.0.0.1"
    const val UPSTREAM_DNS_ADDRESS = "1.1.1.1"

    const val CLIENT_ADDRESS_V6 = "fd00::2"
    const val DNS_ADDRESS_V6 = "fd00::1"

    val routes = listOf(VpnRouteSpec(DNS_ADDRESS, 32))
    val routesV6 = listOf(VpnRouteSpec(DNS_ADDRESS_V6, 128))
}
