package com.vidi.android.ui

internal object DevModeAuthorizationPolicy {
    fun proofForChange(enable: Boolean, proof: String?): String? {
        if (!enable) return null
        return proof?.takeIf { it.isNotBlank() }
    }
}
