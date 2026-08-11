package com.vidi.android.worker

import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AppBlockQuotaStoreTest {
    @Test
    fun splitsMonotonicDurationAtSchoolTimezoneMidnight() {
        val slices = splitAppBlockDuration(
            Instant.parse("2026-01-04T20:59:30Z"),
            90_000L,
            ZoneId.of("Europe/Istanbul"),
        )

        assertEquals(2, slices.size)
        assertEquals(30_000L, slices[0].durationMs)
        assertEquals("2026-01-05", slices[1].date.toString())
        assertEquals(60_000L, slices[1].durationMs)
        assertEquals(90_000L, slices.sumOf { it.durationMs })
    }

    @Test
    fun daylightSavingBoundaryStillConsumesExactlyTheMonotonicDuration() {
        val slices = splitAppBlockDuration(
            Instant.parse("2026-03-08T04:59:30Z"),
            120_000L,
            ZoneId.of("America/New_York"),
        )

        assertTrue(slices.any { it.date.toString() == "2026-03-07" })
        assertTrue(slices.any { it.date.toString() == "2026-03-08" })
        assertEquals(120_000L, slices.sumOf { it.durationMs })
    }

    @Test
    fun ignoresNonPositiveDurations() {
        val zone = ZoneId.of("UTC")
        assertTrue(splitAppBlockDuration(Instant.EPOCH, 0L, zone).isEmpty())
        assertTrue(splitAppBlockDuration(Instant.EPOCH, -1L, zone).isEmpty())
    }
}
