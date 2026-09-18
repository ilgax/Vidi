package com.vidi.android.worker

import com.vidi.android.data.local.StoredLockState
import com.vidi.android.data.local.UNENROLLED_LOCK_REVISION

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
    var state = StoredLockState(revision = UNENROLLED_LOCK_REVISION)
        private set
    var surface = SecureLockSurface.NONE
        private set
    var systemLockSucceeded = false
        private set
    private var pendingSystemLock = false
    private var lastAttempt: Long? = null
    private var observedKeyguardLocked = false

    fun committed(updated: StoredLockState) {
        if (!adopt(updated)) return
        reconcile()
    }

    /**
     * Applies committed-state ordering without touching the platform. Used by
     * the Direct Boot handoff to hydrate the active device-protected marker
     * into the enforcer synchronously, before any surface callback can
     * reconcile the default unlocked state and remove a pre-armed blocker.
     *
     * Returns false when the update is stale or would flip lock intent at an
     * equal revision; those guarantees are unchanged.
     */
    fun adopt(updated: StoredLockState): Boolean {
        if (updated.revision < state.revision) return false
        if (updated.revision == state.revision && (updated.lockedUntil != null) != (state.lockedUntil != null)) return false
        if (updated.revision > state.revision && updated.lockedUntil != null) pendingSystemLock = true
        state = updated
        return true
    }

    /**
     * Terminal in-memory reset for authoritative server-side enrollment
     * termination only. After this, any revision from the next enrollment
     * (including 0 or a lower revision than the previous one) is accepted.
     */
    fun resetForAuthoritativeUnenrollment() {
        state = StoredLockState(revision = UNENROLLED_LOCK_REVISION)
        platform.remove()
        surface = SecureLockSurface.NONE
        pendingSystemLock = false
        systemLockSucceeded = false
        lastAttempt = null
        observedKeyguardLocked = false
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

/**
 * Explicit Direct Boot handoff ordering. The minimal device-protected marker is
 * hydrated into the in-memory [SecureLockEnforcer] synchronously, and only then
 * may [adoptRuntimeCallbacks] run. Callbacks such as Accessibility adoption or
 * surface attach observation therefore reconcile an enforcer that already knows
 * the active revision, and can never remove a valid pre-armed blocker by
 * executing the default unlocked cleanup path.
 *
 * A missing marker leaves the enforcer in its unenrolled domain so the next
 * enrollment's first lock at revision 0 is still accepted.
 */
internal fun initializeSecureLockHandoff(
    marker: SecureLockMarker?,
    enforcer: SecureLockEnforcer,
    adoptRuntimeCallbacks: () -> Unit = {},
) {
    if (marker != null) {
        enforcer.adopt(recoverSecureLockState(StoredLockState(), marker))
    }
    adoptRuntimeCallbacks()
}
