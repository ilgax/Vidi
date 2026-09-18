package com.vidi.android.worker

import android.view.accessibility.AccessibilityEvent
import org.junit.Assert.*
import org.junit.Test

class AccessibilityForegroundTest {
    @Test fun onlyWindowStateAndPackageIdentityAreAccepted() {
        assertEquals("school.app", accessibilityForegroundPackage(AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED, "school.app"))
        assertNull(accessibilityForegroundPackage(AccessibilityEvent.TYPE_VIEW_CLICKED, "school.app"))
        assertNull(accessibilityForegroundPackage(AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED, null))
        assertNull(accessibilityForegroundPackage(AccessibilityEvent.TYPE_WINDOW_STATE_CHANGED, ""))
    }

    @Test fun immediateEventWinsOldPollAndDuplicatesPreserveSession() {
        val state = AccessibilityForegroundState()
        val oldUsage = ForegroundAppSnapshot("old", 10, 10, 100, 100)
        state.accept("blocked", 90, 90)
        assertEquals("blocked", state.snapshot(true, oldUsage)?.packageName)
        state.accept("blocked", 110, 110)
        val snapshot = state.snapshot(true, oldUsage)!!
        assertEquals(90L, snapshot.transitionObservedAtElapsedRealtimeMs)
        assertFalse(snapshot.dnsCorrelationEligible)
        assertFalse(shouldQueueAppBlockAttempt("blocked", "quota", snapshot.packageName!!, "quota"))
        assertEquals(oldUsage, state.snapshot(false, oldUsage))
        state.clear()
        assertEquals(oldUsage, state.snapshot(true, oldUsage))
    }

    @Test fun genuinelyNewerUsageTransitionReconcilesMissedEvent() {
        val state = AccessibilityForegroundState()
        state.accept("old", 90, 90)
        val usage = ForegroundAppSnapshot("new", 120, 120, 130, 130)
        assertEquals(usage, state.snapshot(true, usage))
    }

    @Test fun accessibilityAllowsExistingPipelineWithoutUsagePermissionButNeedsNormalOverlay() {
        assertEquals(AppBlockReadiness.READY, AppBlockReadinessPolicy.resolve("denied", true, true))
        assertEquals(AppBlockReadiness.OVERLAY_PERMISSION_REQUIRED, AppBlockReadinessPolicy.resolve("allowed", false, true))
        assertEquals(AppBlockReadiness.USAGE_ACCESS_REQUIRED, AppBlockReadinessPolicy.resolve("denied", true, false))
    }

    @Test fun refusalHasNoSettingsIntent() {
        assertNull(AccessibilityAccess.settingsIntent(false))
    }
}
