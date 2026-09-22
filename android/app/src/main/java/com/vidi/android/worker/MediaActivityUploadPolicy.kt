package com.vidi.android.worker

import com.vidi.android.data.api.MediaActivityBody
import com.vidi.android.data.api.MediaActivityCheckinBody
import com.vidi.android.data.api.MediaActivityIntervalBody
import java.time.Instant
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

const val MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE = 25
const val MEDIA_ACTIVITY_UPLOAD_DEBOUNCE_MS = 15_000L

/** One activity and the subset of its intervals sent in this request. */
internal data class MediaActivityUploadChunk(
    val activity: MediaActivityRecord,
    val intervals: List<MediaActivityIntervalRecord>,
)

internal fun MediaActivityRecord.toWireBody(
    intervals: List<MediaActivityIntervalRecord>,
): MediaActivityBody = MediaActivityBody(
    client_activity_id = client_activity_id,
    package_name = package_name,
    app_name = app_name,
    title = title,
    creator = creator,
    subtitle = subtitle,
    media_duration_ms = media_duration_ms,
    artwork_sha256 = artwork_sha256,
    app_icon_sha256 = app_icon_sha256,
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

/**
 * Chooses the intervals to upload without ever dropping unsent data.
 *
 * Each activity is capped at [MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST] per
 * request; remaining intervals stay queued for a later request and are only
 * discarded after individual interval acknowledgement. A logical activity with
 * bounded metadata and this interval count always fits the existing 256 KiB
 * telemetry body budget, which `MediaActivityPayloadPolicyTest` pins.
 */
internal object MediaActivityPayloadPolicy {
    const val MAX_BODY_BYTES = 256 * 1024

    private val json = Json { encodeDefaults = true }

    fun fit(
        records: List<MediaActivityRecord>,
        maxActivities: Int = MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE,
        maxIntervals: Int = MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST,
    ): List<MediaActivityUploadChunk> {
        val chunks = mutableListOf<MediaActivityUploadChunk>()
        for (record in records) {
            if (chunks.size >= maxActivities) break
            var unsent = record.intervals
                .filterNot { it.uploaded || it.upload_quarantined || !it.wall_trusted }
                .take(maxIntervals)
            if (unsent.isEmpty()) continue
            if (chunks.isNotEmpty()) {
                while (unsent.size > 1 && encodedSize(chunks + chunk(record, unsent)) > MAX_BODY_BYTES) {
                    unsent = unsent.dropLast(1)
                }
                if (encodedSize(chunks + chunk(record, unsent)) > MAX_BODY_BYTES) break
            }
            chunks += chunk(record, unsent)
        }
        return chunks
    }

    internal fun encodedSize(chunks: List<MediaActivityUploadChunk>): Int =
        json.encodeToString(
            MediaActivityCheckinBody(
                activities = chunks.map { it.activity.toWireBody(it.intervals) },
            ),
        ).toByteArray(Charsets.UTF_8).size

    private fun chunk(
        record: MediaActivityRecord,
        intervals: List<MediaActivityIntervalRecord>,
    ) = MediaActivityUploadChunk(record, intervals)
}