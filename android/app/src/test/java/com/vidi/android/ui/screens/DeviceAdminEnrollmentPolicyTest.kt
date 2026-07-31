package com.vidi.android.ui.screens

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DeviceAdminEnrollmentPolicyTest {
    @Test
    fun `V117 active admin continues enrollment despite platform result code`() {
        assertTrue(shouldContinueAfterDeviceAdminResult(isAdminActive = true))
    }

    @Test
    fun `V117 inactive admin stops enrollment`() {
        assertFalse(shouldContinueAfterDeviceAdminResult(isAdminActive = false))
    }
}
