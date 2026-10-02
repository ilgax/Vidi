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
    fun scheduleReconcile(delayMillis: Long) {}
    fun ceremonyContained(): Boolean = true
    fun lockNow(): Boolean
}

/** Main-thread local state machine. Its inputs are committed authenticated state and OS events. */
internal class SecureLockEnforcer(private val platform: SecureLockPlatform) {
    companion object {
        const val RELOCK_MS = 2_000L
        const val GESTURE_MS = 10_000L
        const val CEREMONY_MS = 60_000L
    }
    var state = StoredLockState(revision = UNENROLLED_LOCK_REVISION)
        private set
    var surface = SecureLockSurface.NONE
        private set
    var systemLockSucceeded = false
        private set
    var ceremonyRevision: Long? = null
        private set
    private var ceremonyDeadline: Long? = null
    private var pendingSystemLock = false
    private var lastAttempt: Long? = null
    private var observedKeyguardLocked = false
    private var attachingSince: Long? = null
    private var relockDeadline: Long? = null
    private var gestureDeadline: Long? = null
    private var taps = 0
    private var lastTap: Long? = null

    fun committed(updated: StoredLockState) {
        if (!adopt(updated)) return
        reconcile()
    }

    fun adopt(updated: StoredLockState): Boolean {
        if (updated.revision < state.revision) return false
        if (updated.revision == state.revision && (updated.lockedUntil != null) != (state.lockedUntil != null)) return false
        if (updated.revision > state.revision) {
            clearInteraction()
            pendingSystemLock = updated.effectiveLocked
            lastAttempt = null
        }
        state = updated
        return true
    }

    /** Restoring accepted intent is not a new teacher Lock command. */
    fun hydratePersisted(updated: StoredLockState) {
        if (adopt(updated)) {
            pendingSystemLock = false
            observedKeyguardLocked = platform.keyguardLocked()
        }
    }

    private fun clearInteraction() {
        relockDeadline = null
        gestureDeadline = null
        taps = 0
        lastTap = null
        ceremonyRevision = null
        ceremonyDeadline = null
    }

    fun resetForAuthoritativeUnenrollment() {
        state = StoredLockState(revision = UNENROLLED_LOCK_REVISION)
        platform.remove()
        surface = SecureLockSurface.NONE
        pendingSystemLock = false
        systemLockSucceeded = false
        lastAttempt = null
        observedKeyguardLocked = false
        clearInteraction()
    }

    /** Touch-down reserves the fixed application gesture deadline; clicks count taps. */
    fun artworkDown() {
        reconcile()
        val now = platform.elapsedRealtime()
        if (!state.effectiveLocked || ceremonyRevision != null || platform.keyguardLocked()) return
        if (surface == SecureLockSurface.APPLICATION && relockDeadline?.let { now < it } == true && gestureDeadline == null) {
            relockDeadline = null
            gestureDeadline = now + GESTURE_MS
            platform.scheduleReconcile(GESTURE_MS)
        }
    }

    fun artworkTap(): Boolean {
        reconcile()
        val now = platform.elapsedRealtime()
        if (!state.effectiveLocked || ceremonyRevision != null) return false
        // TYPE_ACCESSIBILITY_OVERLAY is layered above the keyguard, so after
        // the initial lockNow() the Accessibility blocker covers a keyguard
        // that can never be dismissed underneath it. Its artwork taps are
        // real input; the override Activity shows over the keyguard and asks
        // for its dismissal before Credential Manager. The application overlay
        // sits below the keyguard and only accepts taps after PIN dismissal.
        if (platform.keyguardLocked() && surface != SecureLockSurface.ACCESSIBILITY) return false
        if (surface != SecureLockSurface.ACCESSIBILITY &&
            !(surface == SecureLockSurface.APPLICATION && gestureDeadline?.let { now < it } == true)) return false
        // Match the developer artwork gesture: consecutive taps within 500 ms.
        taps = if (lastTap?.let { now - it < 500 } == true) taps + 1 else 1
        lastTap = now
        if (taps < 10) return false
        relockDeadline = null
        gestureDeadline = null
        taps = 0
        ceremonyRevision = state.revision
        ceremonyDeadline = now + CEREMONY_MS
        platform.scheduleReconcile(CEREMONY_MS)
        return true
    }

    fun ceremonyExpiresAt(): Long? = ceremonyDeadline

    fun ceremonyValid(revision: Long): Boolean {
        reconcile()
        return state.effectiveLocked && ceremonyRevision == revision && state.revision == revision
    }

    fun cancelCeremony() {
        clearInteraction()
        lastAttempt = null
        if (state.effectiveLocked) pendingSystemLock = true
        reconcile()
    }

    fun reconcile() {
        if (!state.effectiveLocked) {
            platform.remove()
            surface = SecureLockSurface.NONE
            pendingSystemLock = false
            systemLockSucceeded = false
            lastAttempt = null
            clearInteraction()
            return
        }
        val previousSurface = surface
        // Always attach/observe the blocker before requesting the system lock.
        surface = platform.attach(state)
        val locked = platform.keyguardLocked()
        val now = platform.elapsedRealtime()
        val authenticationTransition = observedKeyguardLocked && !locked
        observedKeyguardLocked = locked
        // A locked keyguard is evidence the system lock holds, including for
        // intent restored by hydratePersisted, which never calls lockNow.
        if (locked) systemLockSucceeded = true
        if (surface == SecureLockSurface.ATTACHING) {
            val since = attachingSince ?: now.also { attachingSince = it }
            if (now - since < 1_000 && ceremonyRevision == null) {
                platform.scheduleReconcile(1_000 - (now - since))
                return
            }
        } else attachingSince = null
        var usable = surface == SecureLockSurface.ACCESSIBILITY || surface == SecureLockSurface.APPLICATION
        val ceremony = ceremonyRevision
        if (ceremony != null) {
            if (ceremony != state.revision || now >= requireNotNull(ceremonyDeadline) ||
                !usable || !platform.ceremonyContained() || previousSurface != surface) {
                clearInteraction()
                lastAttempt = null
                pendingSystemLock = true
                // Revocation restores the real blocker before the Activity can
                // finish or the system relock is requested.
                surface = platform.attach(state)
                usable = surface == SecureLockSurface.ACCESSIBILITY || surface == SecureLockSurface.APPLICATION
            } else {
                platform.scheduleReconcile(requireNotNull(ceremonyDeadline) - now)
                return
            }
        }
        if (!usable && previousSurface != surface) lastAttempt = null
        if (!usable) { gestureDeadline = null; taps = 0; lastTap = null }
        if (locked) {
            relockDeadline = null
            gestureDeadline = null
            // The Accessibility blocker stays above a locked keyguard and keeps its tap streak.
            if (surface != SecureLockSurface.ACCESSIBILITY) {
                taps = 0
                lastTap = null
            }
        }
        if (surface == SecureLockSurface.APPLICATION && !locked && !pendingSystemLock &&
            (authenticationTransition || previousSurface != SecureLockSurface.APPLICATION) && gestureDeadline == null) {
            relockDeadline = now + RELOCK_MS
        }
        if (surface == SecureLockSurface.ACCESSIBILITY) relockDeadline = null
        if (gestureDeadline?.let { now >= it } == true) {
            clearInteraction()
            lastAttempt = null
            pendingSystemLock = surface == SecureLockSurface.APPLICATION
        }
        if (relockDeadline?.let { now >= it } == true) {
            relockDeadline = null
            pendingSystemLock = true
        }
        // ATTACHING is bounded too; a window that never finishes attaching is
        // not containment and must not suppress Device Admin indefinitely.
        val fallback = !usable && !locked && platform.interactive()
        val retryInitial = !systemLockSucceeded && lastAttempt != null && !locked
        val mayRetry = lastAttempt == null || now - lastAttempt!! >= 1_000 || authenticationTransition
        if (platform.adminActive() && (pendingSystemLock || fallback || retryInitial) && mayRetry) {
            pendingSystemLock = false
            lastAttempt = now
            systemLockSucceeded = platform.lockNow()
        }
        // Poll only while a retry can actually fire; hydrated intent has no
        // failed attempt to retry and must not spin every second.
        val retryPending = !systemLockSucceeded && lastAttempt != null && !locked
        val deadline = listOfNotNull(relockDeadline, gestureDeadline,
            if ((!usable || retryPending) && platform.adminActive()) now + 1_000 else null).minOrNull()
        deadline?.let { platform.scheduleReconcile((it - now).coerceAtLeast(1)) }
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
        enforcer.hydratePersisted(recoverSecureLockState(StoredLockState(), marker).copy(overrideRevision = marker.overrideRevision.takeIf { marker.overridden }))
    }
    adoptRuntimeCallbacks()
}
