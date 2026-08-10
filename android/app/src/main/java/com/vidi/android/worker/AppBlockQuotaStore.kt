package com.vidi.android.worker

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.flow.first
import kotlinx.serialization.Serializable
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.time.DayOfWeek
import java.time.Duration
import java.time.Instant
import java.time.ZoneId
import java.time.temporal.TemporalAdjusters

internal data class AppBlockUsage(
    val dailyMs: Long = 0L,
    val weeklyMs: Long = 0L,
)

@Serializable
private data class QuotaBucket(val usageMs: Long, val updatedAtEpochMs: Long)

internal class AppBlockQuotaStore(
    private val dataStore: DataStore<Preferences>,
) {
    private val json = Json { ignoreUnknownKeys = true }

    suspend fun usage(packageName: String, at: Instant, zone: ZoneId): AppBlockUsage {
        val local = at.atZone(zone)
        val values = read()
        return AppBlockUsage(
            dailyMs = values[bucketKey(packageName, "day", local.toLocalDate().toString())]?.usageMs ?: 0L,
            weeklyMs = values[bucketKey(packageName, "week", weekStart(local).toString())]?.usageMs ?: 0L,
        )
    }

    suspend fun add(packageName: String, startedAt: Instant, endedAt: Instant, zone: ZoneId) {
        if (!endedAt.isAfter(startedAt)) return
        dataStore.edit { prefs ->
            val values = decode(prefs[DeviceStore.APP_BLOCK_QUOTA_USAGE])
            var cursor = startedAt
            while (cursor.isBefore(endedAt)) {
                val local = cursor.atZone(zone)
                val nextDay = local.toLocalDate().plusDays(1).atStartOfDay(zone).toInstant()
                val sliceEnd = minOf(endedAt, nextDay)
                val sliceMs = Duration.between(cursor, sliceEnd).toMillis()
                if (sliceMs > 0L) {
                    val keys = listOf(
                        bucketKey(packageName, "day", local.toLocalDate().toString()),
                        bucketKey(packageName, "week", weekStart(local).toString()),
                    )
                    keys.forEach { key ->
                        val current = values[key]?.usageMs ?: 0L
                        values[key] = QuotaBucket(current + sliceMs, endedAt.toEpochMilli())
                    }
                }
                cursor = sliceEnd
            }
            val bounded = values.entries
                .sortedByDescending { it.value.updatedAtEpochMs }
                .take(MAX_BUCKETS)
                .associate { it.key to it.value }
            prefs[DeviceStore.APP_BLOCK_QUOTA_USAGE] = json.encodeToString(bounded)
        }
    }

    private suspend fun read(): MutableMap<String, QuotaBucket> =
        dataStore.data.first()[DeviceStore.APP_BLOCK_QUOTA_USAGE]?.let(::decode) ?: mutableMapOf()

    private fun decode(value: String?): MutableMap<String, QuotaBucket> = runCatching {
        json.decodeFromString<Map<String, QuotaBucket>>(value.orEmpty()).toMutableMap()
    }.getOrDefault(mutableMapOf())

    private fun bucketKey(packageName: String, period: String, start: String): String =
        "$packageName|$period|$start"

    private fun weekStart(local: java.time.ZonedDateTime) =
        local.toLocalDate().with(TemporalAdjusters.previousOrSame(DayOfWeek.MONDAY))

    private companion object {
        const val MAX_BUCKETS = 512
    }
}
