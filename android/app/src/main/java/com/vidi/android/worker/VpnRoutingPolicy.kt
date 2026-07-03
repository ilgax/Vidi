package com.vidi.android.worker

internal data class VpnRouteSpec(
    val address: String,
    val prefixLength: Int,
)

internal object VpnRoutingPolicy {
    const val CLIENT_ADDRESS = "10.0.0.2"
    const val DNS_ADDRESS = "10.0.0.1"
    const val UPSTREAM_DNS_ADDRESS = "1.1.1.1"

    val routes = listOf(VpnRouteSpec(DNS_ADDRESS, 32))
}
