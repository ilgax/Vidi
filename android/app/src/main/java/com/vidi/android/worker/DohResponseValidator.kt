package com.vidi.android.worker

import org.xbill.DNS.Message
import org.xbill.DNS.Rcode
import java.io.IOException

/**
 * Validates a Vidi DoH HTTP-2xx body into a usable DNS message.
 *
 * A successful HTTP status is not enough: the body must actually be a
 * well-formed DNS response for the original query. RCODE alone (NXDOMAIN,
 * REFUSED, SERVFAIL) is NEVER treated as infrastructure failure — those are
 * valid protocol responses that transported successfully.
 */
internal object DohResponseValidator {

    const val MAX_DNS_RESPONSE_BYTES = 65535
    const val DNS_HEADER_BYTES = 12

    /**
     * Validates [response] against the original [queryPayload].
     *
     * Returns:
     *  - the raw response bytes on success
     *  - null when the HTTP body is unusable (eligible infrastructure
     *    failure: missing/malformed/oversized/transaction-mismatched)
     */
    fun validate(raw: ByteArray?, queryPayload: ByteArray, queryId: Int): ByteArray? {
        if (raw == null || raw.isEmpty()) {
            return null
        }
        if (raw.size > MAX_DNS_RESPONSE_BYTES) {
            return null
        }
        if (raw.size < DNS_HEADER_BYTES) {
            return null
        }
        val id = ((raw[0].toInt() and 0xFF) shl 8) or (raw[1].toInt() and 0xFF)
        if (id != (queryId and 0xFFFF)) {
            return null
        }
        val qrBit = (raw[2].toInt() and 0x80) != 0
        if (!qrBit) {
            return null
        }
        // Full structural validation via the project's DNS library. A valid
        // DNS response with any RCODE (NXDOMAIN/REFUSED/SERVFAIL included)
        // parses successfully here.
        try {
            Message(raw) ?: return null
        } catch (e: IOException) {
            return null
        } catch (e: RuntimeException) {
            return null
        }
        return raw
    }

    /**
     * Extracts the DNS transaction ID from a raw DNS query payload.
     */
    fun queryId(payload: ByteArray): Int =
        if (payload.size >= 2) {
            ((payload[0].toInt() and 0xFF) shl 8) or (payload[1].toInt() and 0xFF)
        } else {
            -1
        }

    /** True for well-formed but non-error transport: never blocks fail-open. */
    fun isProtocolResponse(raw: ByteArray): Boolean {
        if (raw.size < DNS_HEADER_BYTES) return false
        return try {
            val msg = Message(raw) ?: return false
            when (msg.header.rcode) {
                Rcode.NOERROR, Rcode.NXDOMAIN, Rcode.REFUSED, Rcode.SERVFAIL -> true
                else -> true // any rcode inside a valid message is transport-success
            }
        } catch (e: Exception) {
            false
        }
    }
}
