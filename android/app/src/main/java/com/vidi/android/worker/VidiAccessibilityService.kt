package com.vidi.android.worker

import android.accessibilityservice.AccessibilityService
import android.content.Intent
import android.os.UserManager
import android.view.accessibility.AccessibilityEvent

/**
 * Package identity only. Never obtains an event source or window contents.
 *
 * Declared `android:directBootAware="true"` so the already-approved
 * `TYPE_ACCESSIBILITY_OVERLAY` Secure Lock surface can be pre-armed before the
 * first credential unlock. The pre-unlock path must not initialize or depend
 * on credential-protected storage, WorkManager or authenticated API calls.
 */
class VidiAccessibilityService : AccessibilityService() {
    override fun onServiceConnected() {
        super.onServiceConnected()
        if (isUserUnlocked()) {
            EnforcementRuntime.get(this).accessibilityConnected(this)
            HeartbeatWorker.triggerNow(applicationContext)
        } else {
            SecureLockSurfaceHost.setAccessibility(this)
            SecureLockDirectBoot.onAccessibilityChanged(this)
        }
    }

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event == null || event.eventType != AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED) return
        // App-block event handling is credential-aware and starts at unlock.
        if (!isUserUnlocked()) return
        accessibilityForegroundPackage(event.eventType, event.packageName)?.let {
            EnforcementRuntime.get(this).onAccessibilityForeground(it)
        }
    }

    override fun onInterrupt() = Unit

    override fun onUnbind(intent: Intent?): Boolean {
        if (isUserUnlocked()) {
            EnforcementRuntime.get(this).accessibilityDisconnected(this)
            HeartbeatWorker.triggerNow(applicationContext)
        } else {
            SecureLockSurfaceHost.setAccessibility(null)
            SecureLockDirectBoot.onAccessibilityChanged(this)
        }
        return super.onUnbind(intent)
    }

    override fun onDestroy() {
        if (isUserUnlocked()) {
            EnforcementRuntime.existing()?.accessibilityDisconnected(this)
        } else {
            SecureLockSurfaceHost.setAccessibility(null)
        }
        super.onDestroy()
    }

    private fun isUserUnlocked(): Boolean =
        getSystemService(UserManager::class.java)?.isUserUnlocked == true
}

internal fun accessibilityForegroundPackage(type: Int, packageName: CharSequence?): String? =
    if (type == AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED) {
        packageName?.toString()?.takeIf { it.isNotBlank() }
    } else null
