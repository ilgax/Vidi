package com.vidi.android.security

import java.security.MessageDigest

/**
 * PlayIntegrityRequestHash computes the canonical request hash Android must
 * hand to the Standard Play Integrity API so the token is cryptographically
 * bound to this device + challenge pair.
 *
 * ## Canonical encoding (MUST match Core)
 *
 * The exact byte sequence hashed with SHA-256 is:
 *
 * ```
 * vidi-integrity-v1\n
 * device-id\n
 * <lowercase canonical device UUID>\n
 * challenge\n
 * <challenge>\n
 * ```
 *
 * Every field is prefixed by a static label line and terminated by a newline,
 * so the concatenation is unambiguous (no bare `a + b + c`). The device
 * identifier is normalized to the lowercase canonical UUID form on both
 * platforms. Core reproduces the identical digest with
 * `integrity.ComputeRequestHash` (services/core/internal/integrity).
 *
 * Changing this encoding requires an in-lockstep Core change.
 */
object PlayIntegrityRequestHash {

    const val PROTOCOL = "vidi-integrity-v1"

    /** Length of a hex-encoded SHA-256 digest. */
    const val DIGEST_HEX_LENGTH = 64

    /**
     * Renders the canonical message bytes for [deviceId] and [challenge].
     * Accessible so tests can assert the exact golden bytes.
     */
    fun canonicalMessage(deviceIdLowercase: String, challenge: String): ByteArray {
        val message = buildString {
            append(PROTOCOL)
            append('\n')
            append("device-id")
            append('\n')
            append(deviceIdLowercase)
            append('\n')
            append("challenge")
            append('\n')
            append(challenge)
            append('\n')
        }
        return message.encodeToByteArray()
    }

    /**
     * Normalizes a device UUID string to lowercase canonical form. The id can
     * come from the enrollment response (already lowercase) but we normalize
     * defensively so the hash is stable regardless of source casing.
     */
    fun normalizeDeviceId(raw: String): String {
        val trimmed = raw.trim()
        return trimmed.lowercase()
    }

    /** Computes the hex SHA-256 digest that becomes Play Integrity's requestHash. */
    fun compute(deviceId: String, challenge: String): String {
        val normalized = normalizeDeviceId(deviceId)
        val digest = MessageDigest.getInstance("SHA-256")
            .digest(canonicalMessage(normalized, challenge))
        return digest.joinToString("") { "%02x".format(it) }
    }
}
