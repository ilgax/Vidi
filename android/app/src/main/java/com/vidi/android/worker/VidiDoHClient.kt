package com.vidi.android.worker

import android.util.Log
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import java.io.IOException
import java.net.ConnectException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import javax.net.ssl.SSLException
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlin.coroutines.resume

internal class VidiDoHClient(
    private val callFactory: (Request) -> Call,
    private val authHeader: () -> String?,
    private val baseUrl: String = com.vidi.android.BuildConfig.API_BASE_URL,
    @Suppress("UNUSED_PARAMETER")
    private val browserAwareDnsMetadata: (String) -> BrowserAwareDnsMetadata? = { null },
    private val transportReset: () -> Unit = {},
) : BrowserMetadataAwareDoHGateway, VidiDoHTransportResettable {
    companion object {
        const val PROBE_HEADER = "X-Vidi-DNS-Probe"
        const val CLASSIFICATION_HEADER = "X-Vidi-DNS-Classification"
        const val CONFIDENCE_HEADER = "X-Vidi-DNS-Confidence"
        const val FOREGROUND_PACKAGE_HEADER = "X-Vidi-Foreground-Package"
        const val FOREGROUND_OBSERVED_AT_HEADER = "X-Vidi-Foreground-Observed-At"
        const val ROOT_DOMAIN_HEADER = "X-Vidi-DNS-Root-Domain"
        const val BROWSING_SITE_HEADER = "X-Vidi-Browsing-Site"
        const val CLUSTER_STARTED_AT_HEADER = "X-Vidi-DNS-Cluster-Started-At"
        const val CLUSTER_QUERY_COUNT_HEADER = "X-Vidi-DNS-Cluster-Query-Count"
    }

    /** Evicts pooled DoH connections without cancelling the VPN or active calls. */
    override fun resetTransport() {
        transportReset()
    }

    override suspend fun query(
        dnsPayload: ByteArray,
        isProbe: Boolean,
        browserMetadata: BrowserAwareDnsMetadata?,
    ): DohCallOutcome {
        val deviceId = authHeader()
            ?: return DohCallOutcome.FailClosed(statusCode = 0)

        val requestBuilder = Request.Builder()
            .url(VpnRoutingPolicy.endpoint(baseUrl, "dns-query"))
            .post(dnsPayload.toRequestBody("application/dns-message".toMediaType()))
            .addHeader("X-Device-ID", deviceId)
            .addHeader("Accept", "application/dns-message")
        if (isProbe) {
            requestBuilder.addHeader(PROBE_HEADER, "1")
        } else {
            // Metadata was captured in TUN packet-arrival order before the
            // request entered the concurrent DoH worker pool. Never re-sample
            // foreground state here: queue delay must not change attribution.
            browserMetadata?.let { metadata ->
                addBrowserAwareHeaders(requestBuilder, metadata)
            }
        }

        return try {
            val response = execute(requestBuilder.build())
            response.use { resp ->
                classifyResponse(resp, dnsPayload, isProbe)
            }
        } catch (e: SocketTimeoutException) {
            DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.READ_TIMEOUT)
        } catch (e: ConnectException) {
            DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.CONNECTION_FAILURE)
        } catch (e: UnknownHostException) {
            DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.UNREACHABLE_ENDPOINT)
        } catch (e: SSLException) {
            DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.TLS_FAILURE)
        } catch (e: IOException) {
            DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.UNKNOWN)
        }
    }

    private fun addBrowserAwareHeaders(
        requestBuilder: Request.Builder,
        metadata: BrowserAwareDnsMetadata,
    ) {
        requestBuilder
            .addHeader(CLASSIFICATION_HEADER, metadata.classification.wireValue)
            .addHeader(CONFIDENCE_HEADER, metadata.confidencePercent().toString())

        if (metadata.classification != DnsTrafficClassification.BROWSING) return
        metadata.foregroundPackage?.let { requestBuilder.addHeader(FOREGROUND_PACKAGE_HEADER, it) }
        metadata.foregroundObservedAtWallClockMs?.let {
            requestBuilder.addHeader(FOREGROUND_OBSERVED_AT_HEADER, it.toString())
        }
        metadata.registrableDomain?.let { requestBuilder.addHeader(ROOT_DOMAIN_HEADER, it) }
        metadata.site?.let { requestBuilder.addHeader(BROWSING_SITE_HEADER, it) }
        metadata.clusterStartedAtWallClockMs?.let {
            requestBuilder.addHeader(CLUSTER_STARTED_AT_HEADER, it.toString())
        }
        requestBuilder.addHeader(CLUSTER_QUERY_COUNT_HEADER, metadata.dnsQueryCount.toString())

        if (com.vidi.android.BuildConfig.DEBUG) {
            runCatching {
                Log.d(
                    "BrowserAwareDns",
                    "classification=${metadata.classification.wireValue} " +
                        "browser_foreground=${metadata.foregroundIsBrowser} " +
                        "cluster_size=${metadata.dnsQueryCount} score=${metadata.confidencePercent()}",
                )
            }
        }
    }

    private suspend fun execute(request: Request): Response =
        suspendCancellableCoroutine { cont ->
            val call = callFactory(request)
            cont.invokeOnCancellation { call.cancel() }
            call.enqueue(object : Callback {
                override fun onFailure(call: Call, e: IOException) {
                    cont.resumeWith(Result.failure(e))
                }

                override fun onResponse(call: Call, response: Response) {
                    cont.resume(response)
                }
            })
        }

    private fun classifyResponse(response: Response, queryPayload: ByteArray, isProbe: Boolean): DohCallOutcome {
        val status = response.code
        if (isProbe) {
            if (status == 204) {
                return DohCallOutcome.Success(ByteArray(0))
            }
            if (status == 408) {
                return DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.HTTP_408)
            }
            if (status >= 500) {
                return DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.HTTP_5XX)
            }
            return DohCallOutcome.FailClosed(statusCode = status)
        }
        val queryId = DohResponseValidator.queryId(queryPayload)
        if (status in 200..299) {
            val raw = runCatching { response.body?.bytes() }.getOrNull()
            val validated = DohResponseValidator.validate(raw, queryPayload, queryId)
            return if (validated != null) {
                DohCallOutcome.Success(validated)
            } else {
                when {
                    raw != null && raw.size > DohResponseValidator.MAX_DNS_RESPONSE_BYTES ->
                        DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.OVERSIZED_RESPONSE)
                    raw == null || raw.isEmpty() ->
                        DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.MISSING_RESPONSE_BODY)
                    else ->
                        DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.MALFORMED_RESPONSE)
                }
            }
        }
        if (status == 408) {
            return DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.HTTP_408)
        }
        if (status >= 500) {
            return DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.HTTP_5XX)
        }
        return DohCallOutcome.FailClosed(statusCode = status)
    }
}
