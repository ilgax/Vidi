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
    const val DNS_ROUTE_V6_PREFIX = 128
    const val BLOCKING_IO = true
    val routes = listOf(
        VpnRouteSpec(DNS_ADDRESS, 32),
        VpnRouteSpec(DNS_ADDRESS_V6, DNS_ROUTE_V6_PREFIX),
    )

    const val LOCAL_PROXY_HOST = "127.0.0.1"
    val LOCAL_PROXY_EXCLUSIONS = listOf("localhost", "127.0.0.1")

    fun endpoint(baseUrl: String, path: String): String =
        "${baseUrl.trimEnd('/')}/${path.trimStart('/')}"

    /** WebSocket URL of the server's full-tunnel endpoint. */
    fun tunnelEndpoint(baseUrl: String): String =
        endpoint(baseUrl, "tunnel")
}
