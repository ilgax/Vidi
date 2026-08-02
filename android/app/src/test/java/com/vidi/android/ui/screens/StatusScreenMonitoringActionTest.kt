package com.vidi.android.ui.screens

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class StatusScreenMonitoringActionTest {
    @Test
    fun activeMonitoringHidesTheStartAction() {
        assertFalse(shouldShowMonitoringAction(isEnrolled = true, vpnConnected = true))
    }

    @Test
    fun enrolledDeviceWithoutVpnShowsTheStartAction() {
        assertTrue(shouldShowMonitoringAction(isEnrolled = true, vpnConnected = false))
    }

    @Test
    fun unenrolledDeviceNeverShowsTheMonitoringAction() {
        assertFalse(shouldShowMonitoringAction(isEnrolled = false, vpnConnected = false))
    }
}
