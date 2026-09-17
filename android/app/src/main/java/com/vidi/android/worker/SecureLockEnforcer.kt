package com.vidi.android.worker

import com.vidi.android.data.local.StoredLockState

internal enum class SecureLockSurface { NONE, ATTACHING, ACCESSIBILITY, APPLICATION }

internal fun preferredSecureLockSurface(accessibilityConnected: Boolean, applicationOverlayAvailable: Boolean): SecureLockSurface = when {
    accessibilityConnected -> SecureLockSurface.ACCESSIBILITY
    applicationOverlayAvailable -> SecureLockSurface.APPLICATION
    else -> SecureLockSurface.NONE
}

internal interface SecureLockPlatform {
    fun attach(state: StoredLockState): SecureLockSurface
    fun remove()
    fun adminActive(): Boolean
    fun keyguardLocked(): Boolean
    fun interactive(): Boolean = true
    fun elapsedRealtime(): Long
    fun lockNow(): Boolean
}

/** Main-thread local state machine. Its inputs are committed authenticated state and OS events. */
internal class SecureLockEnforcer(private val platform: SecureLockPlatform) {
    var state = StoredLockState(revision = -1)
        private set
    var surface = SecureLockSurface.NONE
        private set
    var systemLockSucceeded = false
        private set
    private var pendingSystemLock = false
    private var lastAttempt: Long? = null
    private var observedKeyguardLocked = false

    fun committed(updated: StoredLockState) {
        if (updated.revision < state.revision) return
        if (updated.revision == state.revision && (updated.lockedUntil != null) != (state.lockedUntil != null)) return
        if (updated.revision > state.revision && updated.lockedUntil != null) pendingSystemLock = true
        state = updated
        reconcile()
    }

    fun reconcile() {
        if (state.lockedUntil == null) {
            platform.remove()
            surface = SecureLockSurface.NONE
            pendingSystemLock = false
            systemLockSucceeded = false
            lastAttempt = null
            return
        }
        // addView/attachment observation always precedes the real system-lock call.
        surface = platform.attach(state)
        if (surface == SecureLockSurface.ATTACHING) return
        val locked = platform.keyguardLocked()
        val now = platform.elapsedRealtime()
        val authenticationTransition = observedKeyguardLocked && !locked
        observedKeyguardLocked = locked
        val mayRetry = lastAttempt == null || now - lastAttempt!! >= 1_000 || authenticationTransition
        if (platform.adminActive() && (pendingSystemLock || (!locked && platform.interactive() && mayRetry))) {
            pendingSystemLock = false
            lastAttempt = now
            systemLockSucceeded = platform.lockNow()
        }
    }
}
