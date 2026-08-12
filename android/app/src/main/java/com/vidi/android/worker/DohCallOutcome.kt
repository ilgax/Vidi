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

/**
 * Coarse infrastructure-failure reasons for degraded-mode diagnostics.
 * Never includes queried domain names.
 */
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

/**
 * Gateway to the Vidi DoH endpoint producing typed [DohCallOutcome]s.
 * Implemented by [VidiDoHClient] in production; faked in JVM tests.
 */
internal interface VidiDoHGateway {
    suspend fun query(dnsPayload: ByteArray, isProbe: Boolean = false): DohCallOutcome
}
