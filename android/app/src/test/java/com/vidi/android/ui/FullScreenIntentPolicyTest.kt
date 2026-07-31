package com.vidi.android.ui

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class FullScreenIntentPolicyTest {
    @Test
    fun preAndroid14DoesNotRequireSettingsPrompt() {
        assertFalse(FullScreenIntentPolicy.requiresSettingsPrompt(33, false))
    }

    @Test
    fun android14RequiresPromptWhenAccessIsMissing() {
        assertTrue(FullScreenIntentPolicy.requiresSettingsPrompt(34, false))
    }

    @Test
    fun android14DoesNotPromptWhenAccessIsGranted() {
        assertFalse(FullScreenIntentPolicy.requiresSettingsPrompt(34, true))
    }

    @Test
    fun android13RequiresNotificationPermissionForLockReadiness() {
        assertTrue(LockAlertReadinessPolicy.requiresNotificationPermission(33, false))
        assertFalse(LockAlertReadinessPolicy.isReady(33, false, true))
    }

    @Test
    fun preAndroid13DoesNotRequireRuntimeNotificationPermission() {
        assertFalse(LockAlertReadinessPolicy.requiresNotificationPermission(32, false))
        assertTrue(LockAlertReadinessPolicy.isReady(32, false, true))
    }

    @Test
    fun android14RequiresBothNotificationAndFullScreenAccess() {
        assertFalse(LockAlertReadinessPolicy.isReady(34, true, false))
        assertTrue(LockAlertReadinessPolicy.isReady(34, true, true))
    }
}
