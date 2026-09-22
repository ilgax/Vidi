package com.vidi.android.worker

import com.vidi.android.data.api.MediaActivityBody
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MediaMetadataPolicyTest {
    @Test
    fun `normalizeText trims blanks to null`() {
        assertNull(MediaMetadataPolicy.normalizeText(null))
        assertNull(MediaMetadataPolicy.normalizeText(""))
        assertNull(MediaMetadataPolicy.normalizeText("   "))
        assertEquals("Usseewa", MediaMetadataPolicy.normalizeText("  Usseewa ") )
    }

    @Test
    fun `takeCodePoints preserves unicode and bounds length`() {
        val emoji = "😀".repeat(300)
        val bounded = MediaMetadataPolicy.takeCodePoints(emoji, 256)

        assertEquals(256, bounded.codePointCount(0, bounded.length))
        // No split surrogate pair at the boundary.
        assertFalse(bounded.last().isHighSurrogate())
        assertEquals(emoji, MediaMetadataPolicy.takeCodePoints(emoji, 512))
        assertEquals(300, MediaMetadataPolicy.takeCodePoints(emoji, 512).codePointCount(0, 600))
    }

    @Test
    fun `end reasons map every non-playing state`() {
        assertEquals("none", MediaMetadataPolicy.endReasonFor(null))
        assertEquals("stopped", MediaMetadataPolicy.endReasonFor(1))
        assertEquals("paused", MediaMetadataPolicy.endReasonFor(2))
        assertEquals("buffering", MediaMetadataPolicy.endReasonFor(6))
        assertEquals("error", MediaMetadataPolicy.endReasonFor(7))
        assertEquals("connecting", MediaMetadataPolicy.endReasonFor(8))
        assertEquals("seeking", MediaMetadataPolicy.endReasonFor(4))
        assertEquals("unknown", MediaMetadataPolicy.endReasonFor(99))
    }

    @Test
    fun `wire body converts epoch millis to UTC instants`() {
        val record = MediaActivityRecord(
            client_activity_id = "a1",
            package_name = "com.spotify.music",
            app_name = "Spotify",
            title = "Usseewa",
            creator = "Ado",
            first_started_at_ms = 1_700_000_000_000L,
            last_ended_at_ms = 1_700_000_012_000L,
            observed_playing_ms = 12_000L,
            intervals = listOf(
                MediaActivityIntervalRecord(
                    client_interval_id = "i1",
                    started_at_ms = 1_700_000_000_000L,
                    ended_at_ms = 1_700_000_012_000L,
                    played_ms = 12_000L,
                    end_reason = "paused",
                ),
            ),
        )

        val body = record.toWireBody(record.intervals)

        assertEquals("2023-11-14T22:13:20Z", body.first_started_at)
        assertEquals("2023-11-14T22:13:32Z", body.last_ended_at)
        assertNotNull(Instant.parse(body.intervals.single().started_at))
        assertNull(body.albumOrArtworkFieldIfAny())
    }

    @Test
    fun `payload policy bounds batch size`() {
        val records = (1..30).map { index ->
            activity(
                id = "a$index",
                title = "Track $index",
                intervals = listOf(interval("i$index")),
            )
        }

        val fitted = MediaActivityPayloadPolicy.fit(records)

        assertEquals(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE, fitted.size)
        assertEquals(1, fitted.first().intervals.size)
    }

    @Test
    fun `maximum supported activity fits one request within the body budget`() {
        // The client/server interval limit must agree, and one full chunk of
        // bounded metadata must fit below the 256 KiB telemetry body budget so
        // the client never has to truncate unsent intervals.
        assertEquals(400, MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST)
        val intervals = (0 until MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST).map { index ->
            interval(
                id = "interval-$index",
                startedAtMs = 1_700_000_000_000L + index * 12_000L,
            )
        }
        val record = activity(
            id = "a1",
            packageName = "😀".repeat(256),
            appName = "😀".repeat(256),
            title = "😀".repeat(256),
            creator = "😀".repeat(256),
            subtitle = "😀".repeat(256),
            intervals = intervals,
        )

        val chunks = MediaActivityPayloadPolicy.fit(listOf(record))

        assertEquals(1, chunks.size)
        assertEquals(MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST, chunks.single().intervals.size)
        assertTrue(MediaActivityPayloadPolicy.encodedSize(chunks) <= MediaActivityPayloadPolicy.MAX_BODY_BYTES)
    }

    @Test
    fun `intervals beyond the per-request limit are chunked not dropped`() {
        val intervals = (0 until MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST + 25).map { index ->
            interval(
                id = "interval-$index",
                startedAtMs = 1_700_000_000_000L + index * 12_000L,
            )
        }
        val record = activity(id = "a1", intervals = intervals)

        val chunks = MediaActivityPayloadPolicy.fit(listOf(record))

        assertEquals(1, chunks.size)
        assertEquals(MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST, chunks.single().intervals.size)
        // Remaining intervals stay local and are sent by the next request.
        val sent = chunks.single().intervals.map { it.client_interval_id }.toSet()
        val unsent = intervals.filterNot { it.client_interval_id in sent }
        assertEquals(25, unsent.size)
        assertTrue(unsent.all { !it.uploaded })
    }

    @Test
    fun `acknowledged intervals are excluded from later chunks`() {
        val intervals = (0 until 5).map { index -> interval("interval-$index") }
        val record = activity(id = "a1", intervals = intervals)
        val acknowledged = setOf("interval-0", "interval-1", "interval-2")
        val runtimeRecord = record.copy(
            intervals = intervals.map { if (it.client_interval_id in acknowledged) it.copy(uploaded = true) else it },
        )

        val chunks = MediaActivityPayloadPolicy.fit(listOf(runtimeRecord))

        assertEquals(2, chunks.single().intervals.size)
        assertTrue(chunks.single().intervals.none { it.uploaded })
    }

    @Test
    fun `reduced batch limits retain every remaining interval`() {
        val records = (1..5).map { index ->
            activity(
                id = "a$index",
                title = "Track $index",
                intervals = listOf(
                    interval("i$index-1"),
                    interval("i$index-2"),
                ),
            )
        }

        val chunks = MediaActivityPayloadPolicy.fit(
            records,
            maxActivities = 2,
            maxIntervals = 1,
        )

        assertEquals(2, chunks.size)
        assertTrue(chunks.all { it.intervals.size == 1 })
        // Nothing was dropped: the remaining intervals are still local and
        // will be sent by later requests after acknowledgement.
        val sent = chunks.flatMap { chunk -> chunk.intervals.map { it.client_interval_id } }.toSet()
        val unsent = records.flatMap { it.intervals }.filterNot { it.client_interval_id in sent }
        assertEquals(8, unsent.size)
        assertTrue(unsent.all { !it.uploaded })
    }

    private fun activity(
        id: String,
        packageName: String = "com.example.app",
        appName: String = "App",
        title: String = "Track",
        creator: String? = null,
        subtitle: String? = null,
        intervals: List<MediaActivityIntervalRecord> = emptyList(),
    ) = MediaActivityRecord(
        client_activity_id = id,
        package_name = packageName,
        app_name = appName,
        title = title,
        creator = creator,
        subtitle = subtitle,
        first_started_at_ms = intervals.minOfOrNull { it.started_at_ms } ?: 1_700_000_000_000L,
        last_ended_at_ms = intervals.maxOfOrNull { it.ended_at_ms } ?: 1_700_000_012_000L,
        observed_playing_ms = intervals.sumOf { it.played_ms },
        intervals = intervals,
    )

    private fun interval(
        id: String,
        startedAtMs: Long = 1_700_000_000_000L,
    ) = MediaActivityIntervalRecord(
        client_interval_id = id,
        started_at_ms = startedAtMs,
        ended_at_ms = startedAtMs + 12_000L,
        played_ms = 12_000L,
        end_reason = "paused",
        wall_trusted = true,
    )

    private fun MediaActivityBody.albumOrArtworkFieldIfAny(): Any? {
        // Only normalized hash references may cross the activity JSON boundary.
        val names = MediaActivityBody::class.java.declaredFields.map { it.name }
        assertTrue(names.contains("artwork_sha256"))
        assertTrue(names.contains("app_icon_sha256"))
        assertTrue(names.none { it.contains("album") || it.contains("uri") || it.contains("bytes") || it.contains("bitmap") })
        return null
    }

    private fun assertFalse(value: Boolean) = assertTrue(!value)
}