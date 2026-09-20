package com.vidi.android.data.api

import okhttp3.Request
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class ApiClientTest {
    @Test
    fun coldStartDeviceIdIsAppliedToCheckinHeader() {
        try {
            ApiClient.updateDeviceId(null)
            val request = Request.Builder()
                .url("http://localhost/api/devices/checkin")
                .build()

            assertNull(ApiClient.applyDeviceAuthentication(request).header("X-Device-ID"))

            ApiClient.updateDeviceId("persisted-device-id")

            assertEquals(
                "persisted-device-id",
                ApiClient.applyDeviceAuthentication(request).header("X-Device-ID"),
            )

            // Request-scoped identity is never overwritten by the mutable
            // global cache.
            val scoped = Request.Builder()
                .url("http://localhost/api/mdm/checkin/media-activity")
                .header("X-Device-ID", "batch-enrollment-token")
                .build()
            assertEquals(
                "batch-enrollment-token",
                ApiClient.applyDeviceAuthentication(scoped).header("X-Device-ID"),
            )
        } finally {
            ApiClient.updateDeviceId(null)
        }
    }
}
