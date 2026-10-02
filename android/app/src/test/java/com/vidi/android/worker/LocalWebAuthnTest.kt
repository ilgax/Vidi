package com.vidi.android.worker

import com.vidi.android.data.api.LocalLockVerifier
import java.security.KeyPair
import java.security.KeyPairGenerator
import java.security.MessageDigest
import java.security.Signature
import java.security.spec.ECGenParameterSpec
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test

class LocalWebAuthnTest {
    private val pair = KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec("secp256r1")) }.generateKeyPair()
    private val credential = ByteArray(32) { it.toByte() }
    private val verifier = LocalLockVerifier("reference", b64(credential), b64(pair.public.encoded), -7,
        "vidi.example", listOf("android:apk-key-hash:authorized"), b64("developer".toByteArray()), false)

    private fun assertion(attempt: LocalWebAuthnAttempt, key: KeyPair = pair, id: ByteArray = credential,
        challenge: String? = null, rp: String = verifier.rp_id, origin: String = verifier.origins.single(),
        type: String = "webauthn.get", flags: Int = 5, user: String = verifier.user_handle): String {
        val request = Json.parseToJsonElement(attempt.requestJson()).jsonObject
        val client = buildJsonObject {
            put("type", type); put("challenge", challenge ?: request.getValue("challenge").jsonPrimitive.content)
            put("origin", origin); put("crossOrigin", false)
        }.toString().toByteArray()
        val auth = hash(rp.toByteArray()) + byteArrayOf(flags.toByte(), 0, 0, 0, 1)
        val signature = Signature.getInstance(if (key.public.algorithm == "RSA") "SHA256withRSA" else "SHA256withECDSA").run {
            initSign(key.private); update(auth); update(hash(client)); sign()
        }
        return buildJsonObject {
            put("id", b64(id)); put("rawId", b64(id)); put("type", "public-key")
            putJsonObject("response") {
                put("clientDataJSON", b64(client)); put("authenticatorData", b64(auth))
                put("signature", b64(signature)); put("userHandle", user)
            }
        }.toString()
    }

    @Test fun designatedCredentialSucceedsAndRequestIsScoped() {
        val attempt = LocalWebAuthnAttempt(verifier)
        val request = Json.parseToJsonElement(attempt.requestJson()).jsonObject
        assertEquals(1, request.getValue("allowCredentials").jsonArray.size)
        assertEquals(verifier.credential_id, request.getValue("allowCredentials").jsonArray.single().jsonObject.getValue("id").jsonPrimitive.content)
        assertTrue(attempt.verify(assertion(attempt)))
    }

    @Test fun otherCredentialsEvenFromSameDeveloperFail() {
        for (owner in listOf(verifier.user_handle, b64("another-developer".toByteArray()))) {
            val attempt = LocalWebAuthnAttempt(verifier)
            assertFalse(attempt.verify(assertion(attempt, id = ByteArray(32) { 42 }, user = owner)))
        }
    }

    @Test fun wrongChallengeRpOriginTypeFlagsSignatureOrUserFails() {
        val invalid = listOf<(LocalWebAuthnAttempt) -> String>(
            { assertion(it, challenge = b64(ByteArray(32))) },
            { assertion(it, rp = "other.example") },
            { assertion(it, origin = "android:apk-key-hash:untrusted") },
            { assertion(it, type = "webauthn.create") },
            { assertion(it, flags = 1) }, { assertion(it, flags = 4) },
            { assertion(it, flags = 0x45) }, { assertion(it, flags = 0x85) },
            { assertion(it, flags = 0x15) }, { assertion(it, flags = 0x1d) },
            { assertion(it, key = KeyPairGenerator.getInstance("EC").apply { initialize(ECGenParameterSpec("secp256r1")) }.generateKeyPair()) },
            { assertion(it, user = b64("other".toByteArray())) },
        )
        invalid.forEach { make -> val attempt = LocalWebAuthnAttempt(verifier); assertFalse(attempt.verify(make(attempt))) }
    }

    @Test fun malformedIncompleteMissingVerifierAndUnsupportedAlgorithmFailClosed() {
        for (raw in listOf("", "{}", "null", "{", "[]", "{\"type\":42}", "x".repeat(33_000))) {
            assertFalse(LocalWebAuthnAttempt(verifier).verify(raw))
        }
        assertFalse(LocalWebAuthnAttempt(null).verify("{}"))
        val unsupported = LocalWebAuthnAttempt(verifier.copy(algorithm = -8))
        assertFalse(unsupported.verify(assertion(unsupported)))
        val badKey = LocalWebAuthnAttempt(verifier.copy(public_key_spki = "AAAA"))
        assertFalse(badKey.verify(assertion(badKey)))
    }

    @Test fun replayAndRetryUsingConsumedChallengeFail() {
        val first = LocalWebAuthnAttempt(verifier)
        val response = assertion(first)
        assertTrue(first.verify(response))
        assertFalse(first.verify(response))
        assertFalse(LocalWebAuthnAttempt(verifier).verify(response))
        val failed = LocalWebAuthnAttempt(verifier)
        val otherwiseValid = assertion(failed)
        assertFalse(failed.verify("{}"))
        assertFalse(failed.verify(otherwiseValid))
    }

    @Test fun scopedAssertionMayOmitOptionalUserHandle() {
        val attempt = LocalWebAuthnAttempt(verifier)
        val response = Json.parseToJsonElement(assertion(attempt)).jsonObject
        val withoutHandle = JsonObject(response + ("response" to JsonObject(response.getValue("response").jsonObject - "userHandle")))
        assertTrue(attempt.verify(withoutHandle.toString()))
    }

    @Test fun playServicesDoubleEncodedHandleMustWrapTheOwner() {
        val owner = LocalWebAuthnAttempt(verifier)
        assertTrue(owner.verify(assertion(owner, user = b64(verifier.user_handle.toByteArray()))))
        val other = LocalWebAuthnAttempt(verifier)
        assertFalse(other.verify(assertion(other, user = b64(b64("other".toByteArray()).toByteArray()))))
    }

    @Test fun ambiguousDuplicateMembersFailClosedEvenWithValidSignature() {
        val attempt = LocalWebAuthnAttempt(verifier)
        val response = assertion(attempt)
        val duplicate = response.replace("\"type\":\"public-key\"", "\"type\":\"public-key\",\"type\":\"public-key\"")
        assertFalse(attempt.verify(duplicate))
    }

    @Test fun rsaAndAlgorithmKeyMismatch() {
        val rsa = KeyPairGenerator.getInstance("RSA").apply { initialize(2048) }.generateKeyPair()
        val attempt = LocalWebAuthnAttempt(verifier.copy(algorithm = -257, public_key_spki = b64(rsa.public.encoded)))
        assertTrue(attempt.verify(assertion(attempt, key = rsa)))
        val mismatch = LocalWebAuthnAttempt(verifier.copy(algorithm = -257))
        assertFalse(mismatch.verify(assertion(mismatch)))
    }

    private fun b64(value: ByteArray) = LocalWebAuthnAttempt.encode(value)
    private fun hash(value: ByteArray) = MessageDigest.getInstance("SHA-256").digest(value)
}
