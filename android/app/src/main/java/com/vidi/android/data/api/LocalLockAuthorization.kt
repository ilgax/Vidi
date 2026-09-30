package com.vidi.android.data.api

import kotlinx.serialization.Serializable

/** Non-secret server authorization; never derived from developer key metadata. */
@Serializable
data class LocalLockAuthorization(
    val version: Long,
    val device_id: String,
    val enrollment_generation: String,
    val verifier: LocalLockVerifier? = null,
)

@Serializable
data class LocalLockVerifier(
    val credential_reference: String,
    val credential_id: String,
    val public_key_spki: String,
    val algorithm: Int,
    val rp_id: String,
    val origins: List<String>,
    val user_handle: String,
    val backup_eligible: Boolean? = null,
)

@Serializable
data class LocalLockOverrideEvent(
    val client_event_id: String,
    val enrollment_generation: String,
    val lock_revision: Long,
    val credential_reference: String,
    val authorization_version: Long,
    val occurred_at: String,
)
