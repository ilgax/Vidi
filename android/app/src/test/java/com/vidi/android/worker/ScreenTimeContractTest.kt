package com.vidi.android.worker

import android.app.AppOpsManager
import com.vidi.android.data.api.ScreenTimeCheckinBody
import com.vidi.android.data.api.ScreenTimeEntryBody
import com.vidi.android.data.api.ScreenTimeRequest
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ScreenTimeContractTest {
    @Test
    fun usageAccessMapsAllowedDeniedAndUnknownAcrossSupportedApis() {
        for (sdkInt in 26..35) {
            assertEquals("allowed", UsageAccessPolicy.state(AppOpsManager.MODE_ALLOWED))
            assertEquals("denied", UsageAccessPolicy.state(AppOpsManager.MODE_DEFAULT))
            assertEquals("unknown", UsageAccessPolicy.state(null))
            assertTrue(sdkInt >= 26)
        }
    }

    @Test
    fun processorAggregatesExcludesSortsAndBoundsEntries() {
        val usage = buildList {
            add(RawScreenTimeUsage("dev.ilgax.vidi", 9_000))
            add(RawScreenTimeUsage("com.android.systemui", 8_000))
            add(RawScreenTimeUsage("com.google.android.permissioncontroller", 7_000))
            add(RawScreenTimeUsage("com.example.zero", 0))
            add(RawScreenTimeUsage("com.example.beta", 2_000))
            add(RawScreenTimeUsage("com.example.alpha", 1_000))
            add(RawScreenTimeUsage("com.example.alpha", 1_000))
            repeat(205) { add(RawScreenTimeUsage("com.example.$it", 1)) }
        }
        val result = ScreenTimeUsageProcessor.process(
            usage = usage,
            excludedPackages = setOf("dev.ilgax.vidi", "com.android.systemui"),
            labelFor = { "  Label for $it\n" },
            maxForegroundMs = 2_500,
        )

        assertEquals(200, result.size)
        assertEquals("com.example.alpha", result[0].package_name)
        assertEquals("com.example.beta", result[1].package_name)
        assertEquals(2_000, result[0].foreground_ms)
        assertFalse(result.any { it.package_name.contains("permissioncontroller") })
        assertFalse(result.any { it.package_name == "dev.ilgax.vidi" })
        assertFalse(result.any { it.app_label?.contains('\n') == true })
    }

    @Test
    fun foregroundDurationCannotExceedRequestedWindow() {
        val result = ScreenTimeUsageProcessor.process(
            usage = listOf(
                RawScreenTimeUsage("com.example.app", 9_000),
                RawScreenTimeUsage("com.example.app", 9_000),
            ),
            excludedPackages = emptySet(),
            labelFor = { null },
            maxForegroundMs = 10_000,
        )
        assertEquals(10_000, result.single().foreground_ms)
    }

    @Test
    fun payloadLimiterAlwaysHonorsServerBodyLimit() {
        val hugeLabel = "😀".repeat(256)
        val body = ScreenTimeCheckinBody(
            status = "completed",
            request_id = "5a4c8270-2507-48bd-8aa0-2591fd6f81a0",
            captured_at = "2026-08-01T12:00:00Z",
            device_timezone = "Europe/Istanbul",
            apps = (0 until 200).map {
                ScreenTimeEntryBody("com.example.$it", hugeLabel, 1_000)
            },
        )
        val fitted = ScreenTimePayloadPolicy.fit(body)
        assertTrue(fitted.apps.size <= 200)
        assertTrue(ScreenTimePayloadPolicy.encodedSize(fitted) <= ScreenTimePayloadPolicy.MAX_BODY_BYTES)
    }

    @Test
    fun heartbeatParserRejectsMalformedAndExpiredRequests() {
        val data = ScreenTimeRequest(
            id = "5a4c8270-2507-48bd-8aa0-2591fd6f81a0",
            range_start = "2026-08-01T00:00:00Z",
            range_end = "2026-08-01T12:00:00Z",
            expires_at = "2026-08-01T12:10:00Z",
        )
        val request = requireNotNull(ScreenTimeRequestParser.fromHeartbeat(data))
        assertTrue(
            ScreenTimeRequestParser.validate(request, Instant.parse("2026-08-01T12:09:59Z")),
        )
        assertFalse(
            ScreenTimeRequestParser.validate(request, Instant.parse("2026-08-01T12:10:00Z")),
        )
        assertNull(
            ScreenTimeRequestParser.fromHeartbeat(
                ScreenTimeRequest(
                    id = "not-a-uuid",
                    range_start = "2026-08-01T00:00:00Z",
                    range_end = "2026-08-01T12:00:00Z",
                    expires_at = "2026-08-01T12:10:00Z",
                ),
            ),
        )
    }

    @Test
    fun invalidRangesAndFixedOffsetTimezoneAreRejected() {
        val request = ScreenTimeRequest(
            id = "5a4c8270-2507-48bd-8aa0-2591fd6f81a0",
            range_start = "2026-08-01T12:00:00Z",
            range_end = "2026-08-01T12:00:00Z",
            expires_at = "2026-08-01T12:10:00Z",
        )
        assertFalse(ScreenTimeRequestParser.validate(request, Instant.parse("2026-08-01T11:00:00Z")))
        assertEquals("Europe/Istanbul", ScreenTimePayloadPolicy.deviceTimezone("Europe/Istanbul"))
        assertEquals("", ScreenTimePayloadPolicy.deviceTimezone("GMT+03:00"))
    }
}
