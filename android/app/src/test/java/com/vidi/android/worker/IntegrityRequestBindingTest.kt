package com.vidi.android.worker

import com.vidi.android.data.api.IntegrityChallengeResponse
import com.vidi.android.security.PlayIntegrityRequestHash
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Test

class IntegrityRequestBindingTest {

    private val canonicalDeviceId = "123e4567-e89b-12d3-a456-426614174000"
    private val challenge = "abc-123-challenge"

    @Test
    fun usesCanonicalUuidFromAuthenticatedChallengeInsteadOfSignedCredential() {
        // Enrollment persists this opaque credential for X-Device-ID auth. It
        // must not be parsed or used as the Play Integrity hash input.
        val signedCredential = "v1.$canonicalDeviceId.example-signature"
        val response = IntegrityChallengeResponse(
            challenge = challenge,
            device_id = canonicalDeviceId,
        )

        val expected = PlayIntegrityRequestHash.compute(canonicalDeviceId, challenge)
        assertEquals(expected, IntegrityRequestBinding.computeRequestHash(response))
        assertNotEquals(expected, PlayIntegrityRequestHash.compute(signedCredential, challenge))
    }

    @Test
    fun rejectsIncompleteChallengeResponse() {
        assertNull(
            IntegrityRequestBinding.computeRequestHash(
                IntegrityChallengeResponse(challenge = "", device_id = canonicalDeviceId),
            ),
        )
        assertNull(
            IntegrityRequestBinding.computeRequestHash(
                IntegrityChallengeResponse(challenge = challenge, device_id = ""),
            ),
        )
    }
}
