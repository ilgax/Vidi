package com.vidi.android.worker

internal data class VpnRouteSpec(
    val address: String,
    val prefixLength: Int,
)

internal object VpnRoutingPolicy {
    const val CLIENT_ADDRESS = "10.0.0.2"
    const val DNS_ADDRESS = "10.0.0.1"
    const val BLOCKING_IO = true
    val routes = listOf(VpnRouteSpec(DNS_ADDRESS, 32))

    fun endpoint(baseUrl: String, path: String): String =
        "${baseUrl.trimEnd('/')}/${path.trimStart('/')}"
}
