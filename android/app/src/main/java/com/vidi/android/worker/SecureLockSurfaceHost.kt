package com.vidi.android.worker

import android.content.Context

/**
 * One process-scoped Secure Lock surface owner shared by Direct Boot pre-arming
 * and the credential-aware EnforcementRuntime. The same [SecureLockOverlay]
 * instance is adopted during the post-unlock handoff, so protection is not
 * intentionally torn down and recreated with a visible gap.
 *
 * This is not a service, a process or a worker: it only holds references for
 * the existing in-process Accessibility overlay and runtime.
 */
internal object SecureLockSurfaceHost {
    @Volatile
    private var accessibility: VidiAccessibilityService? = null
    @Volatile
    private var changed: () -> Unit = {}
    @Volatile
    private var artworkDown: () -> Unit = {}
    @Volatile
    private var artworkTap: () -> Unit = {}
    @Volatile
    private var instance: SecureLockOverlay? = null

    val accessibilityService: VidiAccessibilityService? get() = accessibility

    fun overlay(context: Context): SecureLockOverlay {
        instance?.let { return it }
        synchronized(this) {
            instance?.let { return it }
            return SecureLockOverlay(
                context.applicationContext,
                { accessibility },
                { changed() },
                { artworkDown() },
                { artworkTap() },
            ).also { instance = it }
        }
    }

    fun setAccessibility(service: VidiAccessibilityService?) {
        accessibility = service
    }

    fun setArtworkListeners(down: () -> Unit, tap: () -> Unit) {
        artworkDown = down
        artworkTap = tap
    }

    fun setChangedListener(listener: () -> Unit) {
        changed = listener
    }
}
