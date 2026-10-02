package com.vidi.android.worker

import android.util.Log
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.net.HttpURLConnection
import java.net.URL

/**
 * Checks whether the underlying (non-VPN) network reaches the Internet at
 * all, independently of Vidi. Used before entering degraded DNS mode so a
 * Wi-Fi network without Internet is not mistaken for a Vidi DoH outage.
 *
 * Requests well-known HTTPS "generate_204" endpoints through the underlying
 * network; any 204 proves Internet access. Captive portals (redirects or TLS
 * interception), DNS failures and timeouts all count as unreachable.
 */
internal class InternetReachabilityCheck(
    private val networkProvider: UnderlyingNetworkProvider,
) {
    companion object {
        private const val TAG = "VidiReachability"
        private const val TIMEOUT_MS = 5_000

        internal val CHECK_URLS = listOf(
            "https://www.gstatic.com/generate_204",
            "https://www.google.com/generate_204",
        )
    }

    suspend fun isInternetReachable(): Boolean = withContext(Dispatchers.IO) {
        val network = (networkProvider.currentUnderlyingNetwork() as? AndroidNetworkHandle)
            ?.network
            ?: return@withContext false
        CHECK_URLS.any { url ->
            runCatching {
                val connection = network.openConnection(URL(url)) as HttpURLConnection
                try {
                    connection.connectTimeout = TIMEOUT_MS
                    connection.readTimeout = TIMEOUT_MS
                    connection.instanceFollowRedirects = false
                    connection.useCaches = false
                    connection.responseCode == HttpURLConnection.HTTP_NO_CONTENT
                } finally {
                    connection.disconnect()
                }
            }.onFailure { Log.d(TAG, "reachability check failed: ${it.javaClass.simpleName}") }
                .getOrDefault(false)
        }
    }
}
