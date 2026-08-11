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
import java.time.LocalDate
import java.time.ZoneId
import java.time.temporal.TemporalAdjusters

internal data class AppBlockUsage(
    val dailyMs: Long = 0L,
    val weeklyMs: Long = 0L,
)

@Serializable
private data class QuotaBucket(val usageMs: Long, val updatedAtEpochMs: Long)

internal data class AppBlockQuotaSlice(
    val date: LocalDate,
    val weekStart: LocalDate,
    val durationMs: Long,
)

private fun weekStart(date: LocalDate): LocalDate =
    date.with(TemporalAdjusters.previousOrSame(DayOfWeek.MONDAY))

internal fun splitAppBlockDuration(
    startedAt: Instant,
    durationMs: Long,
    zone: ZoneId,
): List<AppBlockQuotaSlice> {
    if (durationMs <= 0L) return emptyList()

    val slices = mutableListOf<AppBlockQuotaSlice>()
    var cursor = startedAt
    var remaining = durationMs
    while (remaining > 0L) {
        val local = cursor.atZone(zone)
        val nextDay = local.toLocalDate().plusDays(1).atStartOfDay(zone).toInstant()
        val untilBoundary = Duration.between(cursor, nextDay).toMillis()
        val sliceMs = if (untilBoundary > 0L) minOf(remaining, untilBoundary) else remaining
        if (sliceMs <= 0L) break
        val date = local.toLocalDate()
        slices += AppBlockQuotaSlice(date, weekStart(date), sliceMs)
        cursor = cursor.plusMillis(sliceMs)
        remaining -= sliceMs
    }
    return slices
}

internal class AppBlockQuotaStore(
    private val dataStore: DataStore<Preferences>,
) {
    private val json = Json { ignoreUnknownKeys = true }

    suspend fun usage(packageName: String, at: Instant, zone: ZoneId): AppBlockUsage {
        val local = at.atZone(zone)
        val values = read()
        return AppBlockUsage(
            dailyMs = values[bucketKey(packageName, "day", local.toLocalDate().toString())]?.usageMs ?: 0L,
            weeklyMs = values[bucketKey(packageName, "week", weekStart(local.toLocalDate()).toString())]?.usageMs ?: 0L,
        )
    }

    suspend fun add(packageName: String, startedAt: Instant, durationMs: Long, zone: ZoneId) {
        addAll(listOf(PendingQuotaCharge(packageName, startedAt, durationMs, zone)))
    }

    suspend fun addAll(charges: List<PendingQuotaCharge>) {
        if (charges.isEmpty()) return
        dataStore.edit { prefs ->
            val values = decode(prefs[DeviceStore.APP_BLOCK_QUOTA_USAGE])
            val perKeyDelta = mutableMapOf<String, Long>()
            val perKeyUpdatedAt = mutableMapOf<String, Long>()
            charges.forEach { charge ->
                val slices = splitAppBlockDuration(charge.startedAt, charge.durationMs, charge.zone)
                slices.forEach { slice ->
                    val updatedAt = charge.startedAt.plusMillis(charge.durationMs).toEpochMilli()
                    val keys = listOf(
                        bucketKey(charge.packageName, "day", slice.date.toString()),
                        bucketKey(charge.packageName, "week", slice.weekStart.toString()),
                    )
                    keys.forEach { key ->
                        perKeyDelta[key] = (perKeyDelta[key] ?: 0L) + slice.durationMs
                        perKeyUpdatedAt[key] = maxOf(perKeyUpdatedAt[key] ?: 0L, updatedAt)
                    }
                }
            }
            if (perKeyDelta.isEmpty()) return@edit
            perKeyDelta.forEach { (key, delta) ->
                val current = values[key]?.usageMs ?: 0L
                val updatedUsage = if (current >= Long.MAX_VALUE - delta) Long.MAX_VALUE else current + delta
                values[key] = QuotaBucket(updatedUsage, perKeyUpdatedAt[key] ?: 0L)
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

    private companion object {
        const val MAX_BUCKETS = 512
    }
}
