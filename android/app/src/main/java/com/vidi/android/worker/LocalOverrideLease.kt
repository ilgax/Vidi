package com.vidi.android.worker

/** Revocation and the durable commit share one linearization point. */
internal class LocalOverrideLease(
    private val deadlineMillis: Long,
    private val elapsedRealtime: () -> Long,
) {
    private var active = true
    @Synchronized fun revoke() { active = false }
    @Synchronized fun commit(action: () -> Unit): Boolean {
        if (!active || elapsedRealtime() >= deadlineMillis) return false
        action()
        active = false
        return true
    }
}
