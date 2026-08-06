package com.vidi.android.worker

internal data class VpnRouteSpec(
    val address: String,
    val prefixLength: Int,
)

internal object VpnRoutingPolicy {
    const val CLIENT_ADDRESS = "10.0.0.2"
    const val DNS_ADDRESS = "10.0.0.1"
    const val CLIENT_ADDRESS_V6 = "fd00:0:0:1::2"
    const val DNS_ADDRESS_V6 = "fd00:0:0:1::1"
    const val CLIENT_PREFIX_V6 = 64
    const val ROUTE_ALL_V6 = "::/0"
    const val BLOCKING_IO = true
    val routes = listOf(VpnRouteSpec(DNS_ADDRESS, 32), VpnRouteSpec(ROUTE_ALL_V6, 0))

    fun endpoint(baseUrl: String, path: String): String =
        "${baseUrl.trimEnd('/')}/${path.trimStart('/')}"
}
