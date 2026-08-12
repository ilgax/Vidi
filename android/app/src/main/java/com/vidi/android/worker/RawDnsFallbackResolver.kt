package com.vidi.android.worker

import android.net.DnsResolver
import android.net.Network
import android.os.CancellationSignal
import kotlinx.coroutines.suspendCancellableCoroutine
import java.util.concurrent.ExecutorService
import kotlin.coroutines.resume

/**
 * Fallback DNS resolver for degraded mode: asks the Android underlying
 * (non-VPN) physical network's DNS resolver for the ORIGINAL raw query the
 * app sent into the tunnel. Raw DNS bytes preserve arbitrary query types;
 * nothing here converts the request into InetAddress lookups.
 */
internal fun interface RawDnsFallbackResolver {
    /**
     * Resolves [query] through the network identified by [network]. Returns
     * the raw DNS answer bytes (a valid DNS response, any RCODE is fine), or
     * null when the resolver failed (onError / timeout / no network).
     */
    suspend fun query(network: UnderlyingNetworkHandle, query: ByteArray): ByteArray?
}

/**
 * Android DnsResolver-backed fallback. Uses rawQuery with an explicit
 * Network so the query can never be captured by Vidi's own virtual resolver
 * (Vidi itself is excluded from the VPN and the Network is the physical
 * underlying network).
 */
internal class AndroidRawDnsFallbackResolver(
    private val executor: ExecutorService,
    private val dnsResolver: DnsResolver? = null,
) : RawDnsFallbackResolver, AutoCloseable {
    override suspend fun query(network: UnderlyingNetworkHandle, query: ByteArray): ByteArray? {
        val androidNetwork = (network as? AndroidNetworkHandle)?.network ?: return null
        return suspendCancellableCoroutine { cont ->
            val cancellationSignal = CancellationSignal()
            cont.invokeOnCancellation {
                cancellationSignal.cancel()
            }
            (dnsResolver ?: DnsResolver.getInstance()).rawQuery(
                androidNetwork,
                query,
                DnsResolver.FLAG_EMPTY,
                executor,
                cancellationSignal,
                object : DnsResolver.Callback<ByteArray> {
                    override fun onAnswer(answer: ByteArray, rcode: Int) {
                        cont.resume(answer)
                    }

                    override fun onError(error: DnsResolver.DnsException) {
                        cont.resume(null)
                    }
                },
            )
        }
    }

    /**
     * Shuts down the owned executor. Only called on full service stop —
     * never on tunnel RESTART, which must keep the service-lifetime
     * fallback path alive.
     */
    override fun close() {
        executor.shutdown()
    }
}
