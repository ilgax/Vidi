package com.vidi.android.worker

import android.app.usage.UsageEvents
import com.vidi.android.data.api.ScreenTimeCheckinBody
import com.vidi.android.data.api.ScreenTimeEntryBody
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ScreenTimeUsageCollectorTest {
    @Test
    fun processorReportsCategoryMetadataWithoutRecognizingPackageNames() {
        val entries = ScreenTimeUsageProcessor.process(
            usage = listOf(RawScreenTimeUsage("unlisted.app", 30), RawScreenTimeUsage("unknown.app", 20)),
            excludedPackages = emptySet(),
            labelFor = { it },
            categoryFor = { if (it == "unlisted.app") 7 else -1 },
        )
        assertEquals(7, entries.first().app_category)
        assertEquals(null, entries.last().app_category)
        val encoded = kotlinx.serialization.json.Json.encodeToString(
            ScreenTimeEntryBody.serializer(), entries.first(),
        )
        assertTrue(encoded.contains("\"app_category\":7"))
    }

    @Test
    fun collectorUsesLookbackForBoundaryStateAndClampsDurationsToTheServerRange() {
        val start = Instant.parse("2026-03-29T00:00:00Z")
        val end = Instant.parse("2026-03-29T02:00:00Z")
        var queried: Pair<Long, Long>? = null
        val collector = ScreenTimeUsageCollector(
            usageEventsSource = UsageEventsSource { begin, finish ->
                queried = begin to finish
                listOf(
                    event("com.example.boundary", "Main", start.minusSeconds(10), foregroundEvent()),
                    event("com.example.boundary", "Main", start.plusSeconds(10), backgroundEvent()),
                    event("com.example.open", "Main", start.plusSeconds(20), foregroundEvent()),
                )
            },
            packageMetadata = fakeMetadata(),
        )

        val result = collector.collect(start, end)

        assertEquals(start.minusSeconds(24 * 60 * 60).toEpochMilli() to end.toEpochMilli(), queried)
        assertEquals(10_000L, result.single { it.package_name == "com.example.boundary" }.foreground_ms)
        assertEquals(
            end.toEpochMilli() - start.plusSeconds(20).toEpochMilli(),
            result.single { it.package_name == "com.example.open" }.foreground_ms,
        )
    }

    @Test
    fun eventProcessorHandlesApi26To28AndApi29To35ConstantsPlusShutdown() {
        val result = ScreenTimeEventProcessor.aggregate(
            events = listOf(
                event("com.example.api26", "Legacy", 100, foregroundEvent()),
                event("com.example.api26", "Legacy", 200, backgroundEvent()),
                event("com.example.api35", "Modern", 300, UsageEvents.Event.ACTIVITY_RESUMED),
                event("com.example.api35", "Modern", 400, UsageEvents.Event.ACTIVITY_PAUSED),
                event("com.example.shutdown", "Main", 500, UsageEvents.Event.ACTIVITY_RESUMED),
                event("", null, 550, 19),
            ),
            rangeStartMs = 0,
            rangeEndMs = 1_000,
        ).associateBy(RawScreenTimeUsage::packageName)

        assertEquals(100L, result.getValue("com.example.api26").foregroundMs)
        assertEquals(100L, result.getValue("com.example.api35").foregroundMs)
        assertEquals(50L, result.getValue("com.example.shutdown").foregroundMs)
    }

    @Test
    fun processorExcludesPrivatePackagesDropsNonPositiveRowsAndOrdersTiesByPackage() {
        val result = ScreenTimeUsageProcessor.process(
            usage = listOf(
                RawScreenTimeUsage("dev.ilgax.vidi", 100),
                RawScreenTimeUsage("com.android.systemui", 90),
                RawScreenTimeUsage("com.android.permissioncontroller", 80),
                RawScreenTimeUsage("com.android.packageinstaller", 70),
                RawScreenTimeUsage("com.example.z", 5),
                RawScreenTimeUsage("com.example.a", 5),
                RawScreenTimeUsage("com.example.a", 3),
                RawScreenTimeUsage("com.example.zero", 0),
                RawScreenTimeUsage("com.example.negative", -1),
            ),
            excludedPackages = setOf("dev.ilgax.vidi", "com.android.systemui"),
            labelFor = { " App\nLabel " },
            maxForegroundMs = 100,
        )

        assertEquals(
            listOf("com.example.a", "com.example.z"),
            result.map(ScreenTimeEntryBody::package_name),
        )
        assertEquals(listOf(8L, 5L), result.map(ScreenTimeEntryBody::foreground_ms))
        assertEquals("App Label", result.first().app_label)
    }

    @Test
    fun processorCapsAtTwoHundredAndPayloadFitKeepsSerializedBodyWithinCoreLimit() {
        val entries = (0 until 205).map { index ->
            RawScreenTimeUsage("com.example.${index.toString().padStart(3, '0')}", 1)
        }
        val processed = ScreenTimeUsageProcessor.process(
            usage = entries,
            excludedPackages = emptySet(),
            labelFor = { "label-" + "é".repeat(256) },
            maxForegroundMs = 1_000,
        )
        val body = ScreenTimePayloadPolicy.fit(
            ScreenTimeCheckinBody(
                status = "completed",
                request_id = "123e4567-e89b-12d3-a456-426614174000",
                captured_at = "2026-08-01T12:00:00Z",
                device_timezone = "Europe/Istanbul",
                apps = processed,
            ),
        )

        assertEquals(200, processed.size)
        assertTrue(body.apps.size <= 200)
        assertTrue(ScreenTimePayloadPolicy.encodedSize(body) <= 256 * 1024)
        assertFalse(body.apps.any { it.foreground_ms <= 0L })
    }

    private fun fakeMetadata() = object : UsageStatsPackageMetadata {
        override fun excludedPackages(): Set<String> = setOf("dev.ilgax.vidi")

        override fun labelFor(packageName: String): String? = packageName
    }

    private fun event(
        packageName: String,
        className: String?,
        timestamp: Instant,
        eventType: Int,
    ) = event(packageName, className, timestamp.toEpochMilli(), eventType)

    private fun event(
        packageName: String,
        className: String?,
        timestampMs: Long,
        eventType: Int,
    ) = RawScreenTimeEvent(packageName, className, timestampMs, eventType)

    @Suppress("DEPRECATION")
    private fun foregroundEvent() = UsageEvents.Event.MOVE_TO_FOREGROUND

    @Suppress("DEPRECATION")
    private fun backgroundEvent() = UsageEvents.Event.MOVE_TO_BACKGROUND
}
