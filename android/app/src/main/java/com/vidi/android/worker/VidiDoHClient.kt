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

/**
 * Vidi DoH client with typed outcomes (3A/3C/3H).
 *
 * The old `ByteArray?` return conflated every failure; this class classifies
 * every response into:
 *
 *   Success(raw)                      — valid transportable DNS response
 *   EligibleInfrastructure(reason)    — transport/infra failure (may open
 *                                        the fail-open circuit)
 *   FailClosed(status)                — client/auth/policy rejection (never
 *                                        opens the circuit; disables it)
 *
 * CancellationException propagates (never classified, never counted).
 *
 * 429 is classified FailClosed: rate limiting must NEVER open the circuit
 * (prevents flooding the resolver to force unfiltered DNS).
 */
internal class VidiDoHClient(
    private val callFactory: (Request) -> Call,
    private val authHeader: () -> String?,
    private val baseUrl: String = com.vidi.android.BuildConfig.API_BASE_URL,
    private val browserAwareDnsMetadata: (String) -> BrowserAwareDnsMetadata? = { null },
) : VidiDoHGateway {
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

    override suspend fun query(dnsPayload: ByteArray, isProbe: Boolean): DohCallOutcome {
        val deviceId = authHeader()
            ?: return DohCallOutcome.FailClosed(statusCode = 0) // missing identity

        val requestBuilder = Request.Builder()
            .url(VpnRoutingPolicy.endpoint(baseUrl, "dns-query"))
            .post(dnsPayload.toRequestBody("application/dns-message".toMediaType()))
            .addHeader("X-Device-ID", deviceId)
            .addHeader("Accept", "application/dns-message")
        if (isProbe) {
            requestBuilder.addHeader(PROBE_HEADER, "1")
        } else {
            // Classification happens in the bounded DNS worker after the TUN
            // reader has already accepted the packet. The metadata is derived
            // from the DNS question plus a fresh foreground snapshot only.
            runCatching {
                DnsQuestionNameExtractor.hostnameFromQuery(dnsPayload)
                    ?.let(browserAwareDnsMetadata)
            }.getOrNull()?.let { metadata ->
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

        // Only confirmed browsing sends foreground/package and cluster data
        // upstream. Unknown/background DNS remains ordinary DNS telemetry and
        // cannot create a teacher-facing visit.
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
        // The reserved health probe has a dedicated success contract: the
        // server answers HTTP 204 (no DNS body) only for a validated probe.
        // Another 2xx for a probe is not part of the protocol and must not
        // be accepted as success (fail closed on the probe side).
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
            // Any other status (including other 2xx and all 4xx): permanent
            // rejection of the probe — never an infrastructure opening.
            return DohCallOutcome.FailClosed(statusCode = status)
        }
        val queryId = DohResponseValidator.queryId(queryPayload)
        // Successful HTTP with a transportable DNS body.
        if (status in 200..299) {
            val raw = runCatching { response.body?.bytes() }.getOrNull()
            val validated = DohResponseValidator.validate(raw, queryPayload, queryId)
            return if (validated != null) {
                DohCallOutcome.Success(validated)
            } else {
                // Missing/malformed/oversized/transaction-mismatched body on a
                // successful HTTP status: Vidi infrastructure fault. A 204
                // (no body at all) is NOT a valid user DNS response.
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
        // 408 / 5xx: infrastructure trouble, eligible.
        if (status == 408) {
            return DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.HTTP_408)
        }
        if (status >= 500) {
            return DohCallOutcome.EligibleInfrastructure(FailOpenEligibleReason.HTTP_5XX)
        }
        // Any other 4xx (incl. 429): auth/client/policy rejection.
        return DohCallOutcome.FailClosed(statusCode = status)
    }
}
