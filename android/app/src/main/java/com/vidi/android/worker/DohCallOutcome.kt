package com.vidi.android.worker

/**
 * Typed outcome of a Vidi DoH call.
 *
 * The old `ByteArray?` return conflated every failure (timeout, 401, 429,
 * 503, malformed response, missing identity) into null, which made it
 * impossible to distinguish "the Vidi backend is down" from "this device is
 * revoked". The circuit breaker needs these separated:
 *
 * - [Success]: a valid, transportable DNS response (including NXDOMAIN /
 *   REFUSED / SERVFAIL RCODEs carried inside a valid DNS message).
 * - [EligibleInfrastructure]: a transport/infrastructure failure that may
 *   open the fail-open circuit (timeouts, connection/TLS failures, 408,
 *   5xx, malformed/oversized/missing successful-body).
 * - [FailClosed]: a client/auth/policy rejection that must NEVER open the
 *   circuit (any non-408 4xx, missing local device identity).
 */
internal sealed interface DohCallOutcome {
    data class Success(
        val rawDnsResponse: ByteArray,
    ) : DohCallOutcome

    data class EligibleInfrastructure(
        val reason: FailOpenEligibleReason,
    ) : DohCallOutcome

    data class FailClosed(
        val statusCode: Int,
    ) : DohCallOutcome
}

internal enum class FailOpenEligibleReason {
    CONNECT_TIMEOUT,
    READ_TIMEOUT,
    CALL_TIMEOUT,
    CONNECTION_FAILURE,
    TLS_FAILURE,
    HTTP_408,
    HTTP_5XX,
    MALFORMED_RESPONSE,
    OVERSIZED_RESPONSE,
    MISSING_RESPONSE_BODY,
    INVALID_DNS_TRANSACTION,
    UNREACHABLE_ENDPOINT,
    UNKNOWN,
}

internal interface VidiDoHGateway {
    suspend fun query(dnsPayload: ByteArray, isProbe: Boolean = false): DohCallOutcome
}

/**
 * Optional transport reset used only by the fail-open controller's
 * ten-minute last-resort recovery. It must not alter VPN, enrollment, or DNS
 * protection state.
 */
internal interface VidiDoHTransportResettable {
    fun resetTransport()
}

/**
 * Production-capable extension that accepts browser metadata captured before a
 * DNS request enters the concurrent DoH worker pool. Test gateways that do not
 * care about browsing metadata can keep implementing [VidiDoHGateway].
 */
internal interface BrowserMetadataAwareDoHGateway : VidiDoHGateway {
    suspend fun query(
        dnsPayload: ByteArray,
        isProbe: Boolean,
        browserMetadata: BrowserAwareDnsMetadata?,
    ): DohCallOutcome

    override suspend fun query(dnsPayload: ByteArray, isProbe: Boolean): DohCallOutcome =
        query(dnsPayload, isProbe, browserMetadata = null)
}
