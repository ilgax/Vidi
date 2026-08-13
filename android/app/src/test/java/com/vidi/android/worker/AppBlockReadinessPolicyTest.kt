package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Test

class AppBlockReadinessPolicyTest {
    @Test
    fun requiresUsageAccessBeforeOverlayPermission() {
        assertEquals(
            AppBlockReadiness.USAGE_ACCESS_REQUIRED,
            AppBlockReadinessPolicy.resolve("denied", overlayAllowed = false),
        )
    }

    @Test
    fun requiresOverlayPermissionWhenUsageAccessIsAllowed() {
        assertEquals(
            AppBlockReadiness.OVERLAY_PERMISSION_REQUIRED,
            AppBlockReadinessPolicy.resolve("allowed", overlayAllowed = false),
        )
    }

    @Test
    fun isReadyOnlyWhenBothEnforcementPrerequisitesAreAvailable() {
        assertEquals(
            AppBlockReadiness.READY,
            AppBlockReadinessPolicy.resolve("allowed", overlayAllowed = true),
        )
    }
}
