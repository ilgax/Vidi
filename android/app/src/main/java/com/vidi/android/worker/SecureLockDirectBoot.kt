package com.vidi.android.worker

import android.content.Context
import android.os.Handler
import android.os.Looper
import com.vidi.android.data.local.StoredLockState

/**
 * Direct Boot enforcement intent derived from the minimal device-protected
 * marker. The returned state intentionally carries only the revision and
 * indefinite lock intent: teacher message/image and any other credential-
 * protected presentation must never be copied into device-protected storage
 * or read before the first credential unlock.
 */
internal fun directBootSecureLockState(marker: SecureLockMarker?): StoredLockState? =
    marker?.takeIf { it.active && !it.overridden }?.let { StoredLockState(revision = it.revision, lockedUntil = "indefinite") }

/**
 * Best-effort Secure Lock pre-arming before the first credential unlock.
 *
 * Before `UserManager.isUserUnlocked == true` this path may only use the
 * device-protected marker, Direct Boot-safe Android system services, generic
 * local presentation and the already-approved Accessibility overlay. It never
 * touches credential-protected storage, WorkManager, the network, the
 * heartbeat or stored teacher content.
 *
 * The surface is attached through [SecureLockSurfaceHost] so the credential-
 * aware runtime adopts the same overlay at `ACTION_USER_UNLOCKED` instead of
 * removing and recreating it.
 */
internal object SecureLockDirectBoot {
    private val handler = Handler(Looper.getMainLooper())

    /** Called from ACTION_LOCKED_BOOT_COMPLETED. Runs inline on the receiver's main thread. */
    fun onLockedBoot(context: Context) {
        val appContext = context.applicationContext
        val state = directBootSecureLockState(SecureLockMarkerStore(appContext).read()) ?: return
        SecureLockSurfaceHost.overlay(appContext).attach(state)
    }

    /**
     * Called pre-unlock when the Direct Boot-aware AccessibilityService
     * connects or disconnects. Posting lets Android finish tearing down a
     * departing service window before the fallback surface is (re)attached.
     */
    fun onAccessibilityChanged(context: Context) {
        val appContext = context.applicationContext
        handler.post {
            val state = directBootSecureLockState(SecureLockMarkerStore(appContext).read()) ?: return@post
            SecureLockSurfaceHost.overlay(appContext).attach(state)
        }
    }
}
