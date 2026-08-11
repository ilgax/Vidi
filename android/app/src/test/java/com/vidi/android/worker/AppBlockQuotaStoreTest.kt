package com.vidi.android.worker

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalDate
import java.time.ZoneId
import java.time.temporal.TemporalAdjusters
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

    @Test
    fun addAllPersistsPendingChargesAcrossBucketBoundaries() = runBlocking {
        val dataStore = QuotaInMemoryDataStore()
        val store = AppBlockQuotaStore(dataStore)
        val zone = ZoneId.of("Europe/Istanbul")
        val startedAt = Instant.parse("2026-01-04T20:59:30Z")

        store.addAll(
            listOf(
                PendingQuotaCharge("com.a", startedAt, 30_000L, zone),
                PendingQuotaCharge("com.a", startedAt.plusMillis(30_000L), 60_000L, zone),
            ),
        )
        // 20:59:30Z = 23:59:30+03. The first 30s interval ends exactly at
        // Istanbul midnight, so it all lands on Jan 4 local. The second interval
        // starts at midnight and lands fully on Jan 5 local.
        // Readings must use instants whose SCHOOL-ZONE local date is the bucket.
        val day4 = store.usage("com.a", Instant.parse("2026-01-04T15:00:00Z"), zone)
        val day5 = store.usage("com.a", Instant.parse("2026-01-05T00:00:00Z"), zone)
        assertEquals(30_000L, day4.dailyMs)
        assertEquals(60_000L, day5.dailyMs)
        // No usage is lost or duplicated across the boundary
        assertEquals(90_000L, day4.dailyMs + day5.dailyMs)
        // Jan 4 2026 is a Sunday: its Monday-start week bucket is 2025-12-29.
        assertEquals(30_000L, day4.weeklyMs)
        // Jan 5 2026 starts a new Monday-start week bucket.
        assertEquals(60_000L, day5.weeklyMs)
    }

    @Test
    fun existingBucketsAccumulatePendingCharges() = runBlocking {
        val dataStore = QuotaInMemoryDataStore()
        val store = AppBlockQuotaStore(dataStore)
        val zone = ZoneId.of("UTC")
        val startedAt = Instant.parse("2026-08-11T12:00:00Z")

        store.add("com.a", startedAt, 5_000L, zone)
        store.addAll(
            listOf(
                PendingQuotaCharge("com.a", startedAt.plusMillis(5_000L), 7_000L, zone),
                PendingQuotaCharge("com.b", startedAt, 2_000L, zone),
            ),
        )

        assertEquals(12_000L, store.usage("com.a", Instant.parse("2026-08-11T12:30:00Z"), zone).dailyMs)
        assertEquals(2_000L, store.usage("com.b", Instant.parse("2026-08-11T12:30:00Z"), zone).dailyMs)
    }
}

private class QuotaInMemoryDataStore : DataStore<Preferences> {
    private val mutex = Mutex()
    private val state = MutableStateFlow<Preferences>(emptyPreferences())

    override val data: Flow<Preferences> = state

    override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
        mutex.withLock {
            val updated = transform(state.value)
            state.value = updated
            updated
        }
}
