package com.vidi.android.ui

import android.app.Activity
import androidx.credentials.CredentialManager
import androidx.credentials.GetCredentialRequest
import androidx.credentials.GetPublicKeyCredentialOption
import androidx.credentials.PublicKeyCredential
import androidx.credentials.exceptions.GetCredentialCancellationException
import androidx.credentials.exceptions.GetCredentialException
import androidx.credentials.exceptions.GetCredentialInterruptedException
import androidx.credentials.exceptions.GetCredentialProviderConfigurationException
import androidx.credentials.exceptions.NoCredentialException
import androidx.credentials.exceptions.domerrors.NotAllowedError
import androidx.credentials.exceptions.domerrors.SecurityError
import androidx.credentials.exceptions.publickeycredential.GetPublicKeyCredentialDomException
import com.vidi.android.data.api.*
import com.vidi.android.worker.DevControlException
import com.vidi.android.worker.devData
import kotlinx.serialization.json.Json

interface DevAuthFactor {
    val id: String
    val legacy: Boolean
    suspend fun satisfy(activity: Activity, transaction: DevAuthTransaction, value: String): DevAuthTransaction
}

class PasskeyFactor : DevAuthFactor {
    override val id = "passkey"
    override val legacy = false
    override suspend fun satisfy(activity: Activity, transaction: DevAuthTransaction, value: String): DevAuthTransaction {
        try {
            val options = ApiClient.api.beginDevFactor(transaction.transaction_id, id).devData()
            val result = CredentialManager.create(activity).getCredential(
                activity, GetCredentialRequest(
                    listOf(GetPublicKeyCredentialOption(options.options.toString())),
                    preferImmediatelyAvailableCredentials = false,
                ),
            )
            val credential = result.credential as? PublicKeyCredential
                ?: throw DevControlException("no_compatible_credential")
            return ApiClient.api.completeDevFactor(transaction.transaction_id, id,
                DevFactorInput(credential = Json.parseToJsonElement(credential.authenticationResponseJson))).devData()
        } catch (failure: GetCredentialException) {
            android.util.Log.w("PasskeyFactor", "Credential request failed: ${failure.type}", failure)
            throw DevControlException(passkeyErrorCode(failure), passkeyErrorDetail(failure))
        }
    }
}

/** Credential Manager's own type and message, so a developer can diagnose without adb. */
internal fun passkeyErrorDetail(failure: GetCredentialException): String = buildString {
    append(failure.type)
    (failure as? GetPublicKeyCredentialDomException)?.let { append(" / ").append(it.domError.type) }
    failure.errorMessage?.takeIf { it.isNotBlank() }?.let { append(": ").append(it) }
}

/** Keeps Credential Manager failures distinct from network and Core failures. */
internal fun passkeyErrorCode(failure: GetCredentialException): String = when (failure) {
    is GetCredentialCancellationException -> "passkey_cancelled"
    is NoCredentialException -> "no_compatible_credential"
    is GetCredentialInterruptedException -> "passkey_interrupted"
    is GetCredentialProviderConfigurationException -> "passkey_provider_unavailable"
    is GetPublicKeyCredentialDomException -> when (failure.domError) {
        is NotAllowedError -> "passkey_not_allowed"
        is SecurityError -> "rp_app_association_unavailable"
        else -> "passkey_failed"
    }
    else -> "passkey_failed"
}

class PassphraseFactor : DevAuthFactor {
    override val id = "passphrase"
    override val legacy = true
    override suspend fun satisfy(activity: Activity, transaction: DevAuthTransaction, value: String) =
        ApiClient.api.completeDevFactor(transaction.transaction_id, id, DevFactorInput(value)).devData()
}

class RingFactor : DevAuthFactor {
    override val id = "ring"
    override val legacy = true
    override suspend fun satisfy(activity: Activity, transaction: DevAuthTransaction, value: String) =
        ApiClient.api.completeDevFactor(transaction.transaction_id, id, DevFactorInput(value)).devData()
}

/** Rendering follows server progress; it never chooses or advances a factor. */
object DevAuthOrchestrator {
    val factors: Map<String, DevAuthFactor> = listOf(PasskeyFactor(), PassphraseFactor(), RingFactor()).associateBy { it.id }
    fun current(transaction: DevAuthTransaction): DevAuthFactor? {
        val policy = transaction.policy_snapshot
        require(policy.isNotEmpty() && policy.distinct().size == policy.size && policy.all { factors.containsKey(it) })
        require(transaction.current_factor_index in 0..policy.size)
        require(transaction.completed_factors == policy.take(transaction.current_factor_index))
        if (transaction.status == "completed") {
            require(transaction.current_factor_index == policy.size && !transaction.session.isNullOrBlank())
            return null
        }
        require(transaction.status == "pending" && transaction.current_factor_index < policy.size)
        return factors.getValue(policy[transaction.current_factor_index])
    }
}
