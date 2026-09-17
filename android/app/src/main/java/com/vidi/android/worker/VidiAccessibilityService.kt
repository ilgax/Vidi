package com.vidi.android.worker

import android.accessibilityservice.AccessibilityService
import android.content.Intent
import android.view.accessibility.AccessibilityEvent

/** Package identity only. Never obtains an event source or window contents. */
class VidiAccessibilityService : AccessibilityService() {
    override fun onServiceConnected() {
        super.onServiceConnected()
        EnforcementRuntime.get(this).accessibilityConnected(this)
        HeartbeatWorker.triggerNow(applicationContext)
    }

    override fun onAccessibilityEvent(event: AccessibilityEvent?) {
        if (event == null || event.eventType != AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED) return
        accessibilityForegroundPackage(event.eventType, event.packageName)?.let {
            EnforcementRuntime.get(this).onAccessibilityForeground(it)
        }
    }

    override fun onInterrupt() = Unit

    override fun onUnbind(intent: Intent?): Boolean {
        EnforcementRuntime.get(this).accessibilityDisconnected(this)
        HeartbeatWorker.triggerNow(applicationContext)
        return super.onUnbind(intent)
    }

    override fun onDestroy() {
        EnforcementRuntime.get(this).accessibilityDisconnected(this)
        super.onDestroy()
    }
}

internal fun accessibilityForegroundPackage(type: Int, packageName: CharSequence?): String? =
    if (type == AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED) {
        packageName?.toString()?.takeIf { it.isNotBlank() }
    } else null
