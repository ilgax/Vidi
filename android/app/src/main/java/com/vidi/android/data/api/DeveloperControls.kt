package com.vidi.android.data.api

import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonElement

@Serializable
data class DevSettings(
    val dev_mode: Boolean = false,
    val bypass_blocking: Boolean = false,
    val stealth_mode: Boolean = false,
    val hidden_packages: List<String> = emptyList(),
)

@Serializable
data class DevState(
    val device_id: String,
    val revision: Long,
    val desired: DevSettings,
    val applied_revision: Long = 0,
    val actual: DevSettings? = null,
    val apply_error: String = "",
    val status: String = "pending",
)

@Serializable
data class DevStateMutation(val expected_revision: Long, val settings: DevSettings)

@Serializable
data class DevStateReport(val applied_revision: Long, val actual: DevSettings, val apply_error: String = "")

@Serializable
data class DevAuthTransaction(
    val transaction_id: String,
    val policy_snapshot: List<String>,
    val current_factor_index: Int,
    val completed_factors: List<String>,
    val expires_at: String,
    val status: String,
    val session: String? = null,
    val session_expires_at: String? = null,
)

@Serializable
data class DevFactorInput(val value: String = "", val credential: JsonElement? = null)

@Serializable
data class DevPasskeyOptions(val options: JsonElement)
