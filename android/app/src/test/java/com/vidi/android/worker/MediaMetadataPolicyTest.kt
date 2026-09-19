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

        val body = record.toWireBody()

        assertEquals("2023-11-14T22:13:20Z", body.first_started_at)
        assertEquals("2023-11-14T22:13:32Z", body.last_ended_at)
        assertNotNull(Instant.parse(body.intervals.single().started_at))
        assertNull(body.albumOrArtworkFieldIfAny())
    }

    @Test
    fun `payload policy bounds batch size`() {
        val records = (1..30).map { index ->
            MediaActivityRecord(
                client_activity_id = "a$index",
                package_name = "com.example.app",
                app_name = "App",
                title = "Track $index",
                first_started_at_ms = 1_700_000_000_000L + index,
                last_ended_at_ms = 1_700_000_012_000L + index,
                observed_playing_ms = 12_000L,
                intervals = listOf(
                    MediaActivityIntervalRecord(
                        client_interval_id = "i$index",
                        started_at_ms = 1_700_000_000_000L + index,
                        ended_at_ms = 1_700_000_012_000L + index,
                        played_ms = 12_000L,
                        end_reason = "paused",
                    ),
                ),
            )
        }

        val fitted = MediaActivityPayloadPolicy.fit(records)

        assertEquals(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE, fitted.size)
        assertTrue(fitted.all { it is MediaActivityRecord })
    }

    private fun MediaActivityBody.albumOrArtworkFieldIfAny(): Any? {
        // The wire model deliberately has no album/artwork fields.
        val names = MediaActivityBody::class.java.declaredFields.map { it.name }
        assertTrue(names.none { it.contains("album") || it.contains("artwork") || it.contains("thumbnail") })
        return null
    }

    private fun assertFalse(value: Boolean) = assertTrue(!value)
}