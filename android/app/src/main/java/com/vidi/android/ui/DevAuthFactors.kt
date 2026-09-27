package com.vidi.android.ui

import android.app.Activity
import androidx.credentials.CredentialManager
import androidx.credentials.GetCredentialRequest
import androidx.credentials.GetPublicKeyCredentialOption
import androidx.credentials.PublicKeyCredential
import androidx.credentials.exceptions.GetCredentialCancellationException
import androidx.credentials.exceptions.NoCredentialException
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
        } catch (cancelled: GetCredentialCancellationException) {
            throw DevControlException("passkey_cancelled")
        } catch (missing: NoCredentialException) {
            throw DevControlException("no_compatible_credential")
        }
    }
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
