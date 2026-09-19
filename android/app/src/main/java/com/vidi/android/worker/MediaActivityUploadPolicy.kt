package com.vidi.android.worker

import com.vidi.android.data.api.MediaActivityBody
import com.vidi.android.data.api.MediaActivityCheckinBody
import com.vidi.android.data.api.MediaActivityIntervalBody
import java.time.Instant
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

const val MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE = 25
const val MEDIA_ACTIVITY_UPLOAD_DEBOUNCE_MS = 15_000L

internal fun MediaActivityRecord.toWireBody(): MediaActivityBody = MediaActivityBody(
    client_activity_id = client_activity_id,
    package_name = package_name,
    app_name = app_name,
    title = title,
    creator = creator,
    subtitle = subtitle,
    media_duration_ms = media_duration_ms,
    first_started_at = Instant.ofEpochMilli(first_started_at_ms).toString(),
    last_ended_at = Instant.ofEpochMilli(last_ended_at_ms).toString(),
    observed_playing_ms = observed_playing_ms,
    intervals = intervals.map { interval ->
        MediaActivityIntervalBody(
            client_interval_id = interval.client_interval_id,
            started_at = Instant.ofEpochMilli(interval.started_at_ms).toString(),
            ended_at = Instant.ofEpochMilli(interval.ended_at_ms).toString(),
            played_ms = interval.played_ms,
            end_reason = interval.end_reason,
        )
    },
)

/** Keeps a media batch inside the existing 256 KiB telemetry body budget. */
object MediaActivityPayloadPolicy {
    const val MAX_BODY_BYTES = 256 * 1024

    private val json = Json { encodeDefaults = true }

    fun fit(records: List<MediaActivityRecord>): List<MediaActivityRecord> {
        val selected = mutableListOf<MediaActivityRecord>()
        for (record in records) {
            if (selected.size >= MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE) break
            if (selected.isEmpty()) {
                selected += fitSingle(record) ?: continue
                continue
            }
            val candidate = selected + record
            if (encodedSize(candidate) > MAX_BODY_BYTES) break
            selected += record
        }
        return selected
    }

    private fun fitSingle(record: MediaActivityRecord): MediaActivityRecord? {
        var intervals = record.intervals
        while (true) {
            val candidate = record.copy(intervals = intervals)
            if (encodedSize(listOf(candidate)) <= MAX_BODY_BYTES) return candidate
            if (intervals.size <= 1) return null
            intervals = intervals.drop(1)
        }
    }

    private fun encodedSize(records: List<MediaActivityRecord>): Int =
        json.encodeToString(
            MediaActivityCheckinBody(activities = records.map { it.toWireBody() }),
        ).toByteArray(Charsets.UTF_8).size
}