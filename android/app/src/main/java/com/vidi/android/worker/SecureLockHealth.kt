package com.vidi.android.worker

import kotlinx.serialization.Serializable

@Serializable
data class SecureLockHealth(
    val applied_revision: Long = 0,
    val active: Boolean = false,
    val local_override_revision: Long? = null,
    val device_admin_active: Boolean = false,
    val secure_credential: Boolean = false,
    val accessibility_enabled: Boolean = false,
    val accessibility_connected: Boolean = false,
    val accessibility_overlay_active: Boolean = false,
    val application_overlay_available: Boolean = false,
    val application_overlay_active: Boolean = false,
    val keyguard_locked: Boolean = false,
    val system_lock_succeeded: Boolean = false,
)
