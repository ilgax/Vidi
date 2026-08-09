package com.vidi.android.security

import java.security.MessageDigest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Verifies the canonical request-hash encoding that binds an integrity token
 * to a Vidi device + challenge. The golden byte string must remain in lockstep
 * with Core's integrity.CanonicalMessage.
 */
class PlayIntegrityRequestHashTest {

    private val deviceId = "123e4567-e89b-12d3-a456-426614174000"
    private val challenge = "abc-123-challenge"

    @Test
    fun canonicalMessageMatchesCoreGoldenFormat() {
        val expected =
            "vidi-integrity-v1\ndevice-id\n$deviceId\nchallenge\n$challenge\n"
        assertEquals(
            expected,
            PlayIntegrityRequestHash.canonicalMessage(deviceId, challenge)
                .decodeToString(),
        )
    }

    @Test
    fun digestIsHexSha256OfCanonicalMessage() {
        val hash = PlayIntegrityRequestHash.compute(deviceId, challenge)
        assertEquals(PlayIntegrityRequestHash.DIGEST_HEX_LENGTH, hash.length)

        val manual = MessageDigest.getInstance("SHA-256")
            .digest(
                ("vidi-integrity-v1\ndevice-id\n$deviceId\nchallenge\n$challenge\n")
                    .encodeToByteArray(),
            )
            .joinToString("") { "%02x".format(it) }
        assertEquals(manual, hash)
    }

    @Test
    fun hashChangesWithChallengeAndDevice() {
        val base = PlayIntegrityRequestHash.compute(deviceId, challenge)
        assertNotEquals(base, PlayIntegrityRequestHash.compute(deviceId, "other-challenge"))
        assertNotEquals(
            base,
            PlayIntegrityRequestHash.compute("223e4567-e89b-12d3-a456-426614174000", challenge),
        )
    }

    @Test
    fun deviceIdIsNormalizedToLowercase() {
        val upper =
            PlayIntegrityRequestHash.compute(deviceId.uppercase(), challenge)
        val lower = PlayIntegrityRequestHash.compute(deviceId, challenge)
        assertEquals(lower, upper)
    }

    @Test
    fun emptyDeviceIdStillProducedDeterministicHash() {
        // A blank device id is a caller bug, but the client must not crash.
        val h1 = PlayIntegrityRequestHash.compute("", challenge)
        val h2 = PlayIntegrityRequestHash.compute("", challenge)
        assertEquals(h1, h2)
        assertTrue(h1.length == PlayIntegrityRequestHash.DIGEST_HEX_LENGTH)
    }
}
