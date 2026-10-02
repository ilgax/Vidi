package com.vidi.android.worker

import com.vidi.android.data.api.LocalLockVerifier
import java.security.KeyFactory
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.Signature
import java.security.interfaces.ECPublicKey
import java.security.interfaces.RSAPublicKey
import java.security.spec.X509EncodedKeySpec
import java.util.Base64
import kotlinx.serialization.json.*

/** Single-use local challenge. No network, login token, or developer setting is involved. */
internal class LocalWebAuthnAttempt(private val verifier: LocalLockVerifier?) {
    private val challenge = ByteArray(32).also { SecureRandom().nextBytes(it) }
    private var consumed = false

    fun requestJson(): String {
        val key = requireNotNull(verifier)
        return buildJsonObject {
            put("challenge", encode(challenge))
            put("rpId", key.rp_id)
            put("timeout", SecureLockEnforcer.CEREMONY_MS)
            put("userVerification", "required")
            putJsonArray("allowCredentials") {
                add(buildJsonObject { put("type", "public-key"); put("id", key.credential_id) })
            }
        }.toString()
    }

    /** Every result, including malformed input, consumes this challenge. */
    fun verify(assertion: String): Boolean {
        if (consumed) return false
        consumed = true
        return runCatching { validate(requireNotNull(verifier), assertion) }.getOrDefault(false)
    }

    private fun validate(key: LocalLockVerifier, assertion: String): Boolean {
        require(assertion.length <= 32_768)
        require(key.rp_id.isNotBlank() && key.origins.isNotEmpty())
        val credential = strictObject(assertion)
        require(credential.string("type") == "public-key")
        val authorizedID = decode(key.credential_id, 1024)
        require(equal(decode(credential.string("id"), 1024), authorizedID))
        require(equal(decode(credential.string("rawId"), 1024), authorizedID))
        val response = credential.getValue("response").jsonObject
        // A scoped allowCredentials assertion may omit userHandle. The
        // authorized ID/public key already binds its account; if supplied,
        // the handle must agree with that binding.
        // Google Play services encodes the handle a second time; accept that
        // spelling only when it wraps exactly the authorized owner.
        response["userHandle"]?.takeIf { it != JsonNull }?.let {
            val handle = decode(response.string("userHandle"), 128)
            val owner = decode(key.user_handle, 128)
            require(equal(handle, owner) || equal(handle, encode(owner).toByteArray(Charsets.US_ASCII)))
        }
        val clientBytes = decode(response.string("clientDataJSON"), 4096)
        val client = strictObject(Charsets.UTF_8.newDecoder()
            .onMalformedInput(java.nio.charset.CodingErrorAction.REPORT)
            .onUnmappableCharacter(java.nio.charset.CodingErrorAction.REPORT)
            .decode(java.nio.ByteBuffer.wrap(clientBytes)).toString())
        require(client.string("type") == "webauthn.get")
        require(equal(decode(client.string("challenge"), 128), challenge))
        require(client.string("origin") in key.origins)
        client["crossOrigin"]?.let { require(it == JsonPrimitive(false)) }
        require(client["topOrigin"] == null)
        val auth = decode(response.string("authenticatorData"), 4096)
        // No extensions requested. Reject attestation/extension/reserved flags
        // and trailing structures instead of trusting an incomplete parse.
        require(auth.size == 37)
        require(equal(auth.copyOfRange(0, 32), hash(key.rp_id.toByteArray(Charsets.UTF_8))))
        val flags = auth[32].toInt() and 0xff
        require(flags and 0x05 == 0x05) // UP and UV, matching developer policy.
        require(flags and 0xe2 == 0)
        val eligible = flags and 0x08 != 0
        require(flags and 0x10 == 0 || eligible)
        key.backup_eligible?.let { require(it == eligible) }
        val algorithm = when (key.algorithm) {
            -7 -> "EC" to "SHA256withECDSA"
            -257 -> "RSA" to "SHA256withRSA"
            else -> error("Unsupported credential algorithm")
        }
        val public = KeyFactory.getInstance(algorithm.first)
            .generatePublic(X509EncodedKeySpec(decode(key.public_key_spki, 4096)))
        when (public) {
            is ECPublicKey -> {
                // Only ES256/P-256, not any arbitrary EC curve with SHA-256.
                val params = java.security.AlgorithmParameters.getInstance("EC").apply {
                    init(java.security.spec.ECGenParameterSpec("secp256r1"))
                }.getParameterSpec(java.security.spec.ECParameterSpec::class.java)
                require(public.params.curve == params.curve && public.params.generator == params.generator &&
                    public.params.order == params.order && public.params.cofactor == params.cofactor)
            }
            is RSAPublicKey -> require(public.modulus.bitLength() >= 2048)
            else -> error("Unsupported public key")
        }
        return Signature.getInstance(algorithm.second).run {
            initVerify(public)
            update(auth)
            update(hash(clientBytes))
            verify(decode(response.string("signature"), 4096))
        }
    }

    companion object {
        /** Reject ambiguous duplicate members, including escaped spellings. */
        private fun strictObject(raw: String): JsonObject {
            val parsed = Json.parseToJsonElement(raw).jsonObject
            val objects = java.util.ArrayDeque<MutableSet<String>>()
            var index = 0
            while (index < raw.length) {
                when (raw[index]) {
                    '{' -> objects.push(mutableSetOf())
                    '}' -> objects.pop()
                    '"' -> {
                        val start = index++
                        while (index < raw.length && raw[index] != '"') {
                            if (raw[index] == '\\') index++
                            index++
                        }
                        require(index < raw.length)
                        var next = index + 1
                        while (next < raw.length && raw[next].isWhitespace()) next++
                        if (next < raw.length && raw[next] == ':') {
                            val name = Json.parseToJsonElement(raw.substring(start, index + 1)).jsonPrimitive.content
                            require(objects.peek().add(name))
                        }
                    }
                }
                index++
            }
            return parsed
        }

        private fun JsonObject.string(name: String): String = getValue(name).jsonPrimitive.let {
            require(it.isString); it.content
        }
        internal fun encode(value: ByteArray): String = Base64.getUrlEncoder().withoutPadding().encodeToString(value)
        private fun decode(value: String, max: Int): ByteArray {
            require(value.isNotEmpty() && value.length <= max * 2 && value.all { it.isLetterOrDigit() && it.code < 128 || it == '-' || it == '_' })
            return Base64.getUrlDecoder().decode(value).also { require(it.size <= max && encode(it) == value) }
        }
        private fun equal(a: ByteArray, b: ByteArray) = MessageDigest.isEqual(a, b)
        private fun hash(value: ByteArray) = MessageDigest.getInstance("SHA-256").digest(value)
    }
}
