package com.vidi.android.ui

import org.junit.Assert.assertEquals
import org.junit.Test

class DeviceIdDisplayPolicyTest {
    @Test
    fun shortIdsRemainUnchanged() {
        assertEquals("device-123", DeviceIdDisplayPolicy.compact("device-123"))
    }

    @Test
    fun longIdsKeepARecognizablePrefixAndSuffix() {
        assertEquals(
            "0123456789ab...ijklmnop",
            DeviceIdDisplayPolicy.compact("0123456789abcdefghijklmnop"),
        )
    }
}
