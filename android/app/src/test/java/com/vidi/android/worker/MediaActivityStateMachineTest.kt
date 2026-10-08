package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

class MediaActivityStateMachineTest {
    private var idCounter = 0
    private val timeline = Timeline()

    private var bootId = 1L

    private fun newMachine(
        state: MediaActivityStoreState = MediaActivityStoreState(),
        retentionMs: Long = MEDIA_ACTIVITY_LOCAL_RETENTION_MS,
    ) = MediaActivityStateMachine(
        initialState = state,
        localRetentionMs = retentionMs,
        idFactory = { "id-${idCounter++}" },
        bootIdProvider = { bootId },
    )

    private fun MediaActivityStateMachine.play(
        key: String,
        pkg: String,
        title: String?,
        appName: String = pkg,
        metadata: MediaMetadataFields = MediaMetadataFields(title = title),
    ) {
        onSessionAdded(key, pkg, appName, metadata, playing = true, nowElapsedMs = timeline.elapsed, nowWallMs = timeline.wall)
    }

    private fun MediaActivityStateMachine.close(
        key: String,
        reason: String = "paused",
    ) {
        onPlaybackChanged(key, playing = false, endReason = reason, nowElapsedMs = timeline.elapsed, nowWallMs = timeline.wall)
    }

    private fun MediaActivityStateMachine.activities() = snapshot().activities

    @Test
    fun `1 playing time counts`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(20_000)
        machine.close("s1")

        val activity = machine.activities().single()
        assertEquals(20_000L, activity.observed_playing_ms)
        assertEquals(1, activity.intervals.size)
        assertEquals(20_000L, activity.intervals.single().played_ms)
    }

    @Test
    fun `2 paused time does not count`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(10_000)
        machine.close("s1")
        timeline.advance(60_000)
        machine.checkpoint(timeline.elapsed, timeline.wall)
        machine.onSessionRemoved("s1", timeline.elapsed, timeline.wall)

        assertEquals(10_000L, machine.activities().single().observed_playing_ms)
    }

    @Test
    fun `3 buffering time does not count`() {
        val machine = newMachine()
        machine.play("s1", "com.youtube", "Video A")
        timeline.advance(5_000)
        machine.close("s1", reason = "buffering")
        timeline.advance(30_000)
        machine.checkpoint(timeline.elapsed, timeline.wall)

        assertEquals(5_000L, machine.activities().single().observed_playing_ms)
        assertEquals("buffering", machine.activities().single().intervals.single().end_reason)
    }

    @Test
    fun `4 stopped time does not count`() {
        val machine = newMachine()
        machine.play("s1", "com.youtube", "Video A")
        timeline.advance(4_000)
        machine.close("s1", reason = "stopped")
        timeline.advance(30_000)
        machine.checkpoint(timeline.elapsed, timeline.wall)

        assertEquals(4_000L, machine.activities().single().observed_playing_ms)
    }

    @Test
    fun `5 position changes do not change observed-time accounting`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        // Position callbacks while PLAYING carry no elapsed information and
        // must not reset accumulated time.
        machine.onPlaybackChanged("s1", true, "", timeline.elapsed, timeline.wall)
        machine.onPlaybackChanged("s1", true, "", timeline.elapsed, timeline.wall)
        timeline.advance(15_000)
        machine.close("s1")

        assertEquals(15_000L, machine.activities().single().observed_playing_ms)
    }

    @Test
    fun `6 logical activity under ten seconds is discarded`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(9_900)
        machine.close("s1")
        machine.play("s2", "com.youtube", "Video A")

        val activities = machine.activities()
        assertEquals(listOf("Video A"), activities.mapNotNull { it.title })
        assertTrue(activities.none { it.title == "Usseewa" })
    }

    @Test
    fun `7 exactly ten seconds is retained`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(10_000)
        machine.close("s1")
        machine.play("s2", "com.youtube", "Video A")

        val spotify = machine.activities().single { it.package_name == "com.spotify.music" }
        assertEquals(10_000L, spotify.observed_playing_ms)
    }

    @Test
    fun `8 two six-second same title intervals merge and are retained`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        machine.close("s1")
        timeline.advance(3_000)
        machine.play("s2", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        machine.close("s2")

        val activity = machine.activities().single()
        assertEquals(12_000L, activity.observed_playing_ms)
        assertEquals(2, activity.intervals.size)
    }

    @Test
    fun `9 same package and title merge across a very long gap`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        machine.close("s1")
        timeline.advance(20 * 60 * 60 * 1000L)
        machine.play("s2", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        machine.close("s2")

        val activity = machine.activities().single()
        assertEquals(12_000L, activity.observed_playing_ms)
        assertEquals(2, activity.intervals.size)
    }

    @Test
    fun `10 same title in different packages does not merge`() {
        val machine = newMachine()
        machine.play("s1", "com.android.chrome", "News")
        timeline.advance(12_000)
        machine.close("s1")
        machine.play("s2", "com.google.android.youtube", "News")
        timeline.advance(12_000)
        machine.close("s2")

        assertEquals(2, machine.activities().size)
    }

    @Test
    fun `11 same package with different titles does not merge`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.onMetadataChanged(
            "s1",
            MediaMetadataFields(title = "Odo"),
            timeline.elapsed,
            timeline.wall,
        )
        timeline.advance(12_000)
        machine.close("s1")

        val titles = machine.activities().map { it.title }
        assertEquals(listOf("Usseewa", "Odo"), titles)
    }

    @Test
    fun `12 a then b then a does not merge the two a activities`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s1")
        machine.play("s2", "com.google.android.youtube", "Video A")
        timeline.advance(12_000)
        machine.close("s2")
        machine.play("s3", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s3")

        val usseewa = machine.activities().filter { it.title == "Usseewa" }
        assertEquals(2, usseewa.size)
        assertNotEquals(usseewa[0].client_activity_id, usseewa[1].client_activity_id)
    }

    @Test
    fun `13 null title lifecycles do not merge`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", title = null)
        timeline.advance(12_000)
        machine.close("s1")
        machine.play("s2", "com.spotify.music", title = null)
        timeline.advance(12_000)
        machine.close("s2")

        assertEquals(2, machine.activities().size)
    }

    @Test
    fun `14 first title during uninterrupted playback enriches instead of splitting`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", title = null)
        timeline.advance(5_000)
        machine.onMetadataChanged(
            "s1",
            MediaMetadataFields(title = "Usseewa", creator = "Ado"),
            timeline.elapsed,
            timeline.wall,
        )
        timeline.advance(7_000)
        machine.close("s1")

        val activity = machine.activities().single()
        assertEquals("Usseewa", activity.title)
        assertEquals("Ado", activity.creator)
        assertEquals(12_000L, activity.observed_playing_ms)
        assertEquals(1, activity.intervals.size)
    }

    @Test
    fun `15 blank metadata after a known title does not erase or split`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        machine.onMetadataChanged(
            "s1",
            MediaMetadataFields(title = null, creator = null),
            timeline.elapsed,
            timeline.wall,
        )
        timeline.advance(6_000)
        machine.close("s1")

        val activity = machine.activities().single()
        assertEquals("Usseewa", activity.title)
        assertEquals(12_000L, activity.observed_playing_ms)
        assertEquals(1, activity.intervals.size)
    }

    @Test
    fun `16 real title change while playing splits at the metadata-change instant`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        val splitWall = timeline.wall
        machine.onMetadataChanged(
            "s1",
            MediaMetadataFields(title = "Odo"),
            timeline.elapsed,
            timeline.wall,
        )
        timeline.advance(7_000)
        machine.close("s1")

        val first = machine.activities().single { it.title == "Usseewa" }
        val second = machine.activities().single { it.title == "Odo" }
        assertEquals(12_000L, first.observed_playing_ms)
        assertEquals(splitWall, first.last_ended_at_ms)
        assertEquals(7_000L, second.observed_playing_ms)
        assertEquals(splitWall, second.first_started_at_ms)
        assertEquals("metadata_changed", first.intervals.single().end_reason)
    }

    @Test
    fun `new title never inherits the previous item's creator`() {
        val machine = newMachine()
        val youtube = "com.google.android.youtube"
        machine.play(
            "s1",
            youtube,
            "Limit lesson",
            metadata = MediaMetadataFields(title = "Limit lesson", creator = "Math channel", subtitle = "Ep 1", durationMs = 600_000L),
        )
        timeline.advance(12_000)
        // YouTube can publish the next video's title before its channel.
        machine.onMetadataChanged("s1", MediaMetadataFields(title = "Drama episode 17"), timeline.elapsed, timeline.wall)
        timeline.advance(12_000)
        val drama = machine.activities().single { it.title == "Drama episode 17" }
        assertEquals(null, drama.creator)
        assertEquals(null, drama.subtitle)
        assertEquals(null, drama.media_duration_ms)

        machine.onMetadataChanged(
            "s1",
            MediaMetadataFields(title = "Drama episode 17", creator = "TV channel"),
            timeline.elapsed,
            timeline.wall,
        )
        machine.close("s1")

        assertEquals("TV channel", machine.activities().single { it.title == "Drama episode 17" }.creator)
        assertEquals("Math channel", machine.activities().single { it.title == "Limit lesson" }.creator)
    }

    @Test
    fun `17 multiple simultaneous sessions are independently retained`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(2_000)
        machine.play("s2", "com.google.android.youtube", "Video A")
        timeline.advance(8_000)
        machine.close("s1")
        machine.close("s2")

        val spotify = machine.activities().single { it.package_name == "com.spotify.music" }
        val youtube = machine.activities().single { it.package_name == "com.google.android.youtube" }
        assertEquals(10_000L, spotify.observed_playing_ms)
        assertEquals(8_000L, youtube.observed_playing_ms)
    }

    @Test
    fun `18 overlapping sessions keep separate activity durations`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        machine.play("s2", "com.google.android.youtube", "Video A")
        timeline.advance(10_000)
        machine.close("s1")
        machine.close("s2")

        // Per-activity durations are independent; overall union-of-interval
        // time is computed server-side and never double-counts.
        assertEquals(10_000L, machine.activities().single { it.package_name == "com.spotify.music" }.observed_playing_ms)
        assertEquals(10_000L, machine.activities().single { it.package_name == "com.google.android.youtube" }.observed_playing_ms)
    }

    @Test
    fun `19 per-app totals remain independent across multiple items`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s1")
        machine.play("s2", "com.spotify.music", "Odo")
        timeline.advance(12_000)
        machine.close("s2")
        machine.play("s3", "com.google.android.youtube", "Video A")
        timeline.advance(12_000)
        machine.close("s3")

        val spotify = machine.activities().filter { it.package_name == "com.spotify.music" }
        assertEquals(2, spotify.size)
        assertEquals(24_000L, spotify.sumOf { it.observed_playing_ms })
        assertEquals(12_000L, machine.activities().single { it.package_name == "com.google.android.youtube" }.observed_playing_ms)
    }

    @Test
    fun `20 controller removal while playing closes safely`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.onSessionRemoved("s1", timeline.elapsed, timeline.wall)

        val activity = machine.activities().single()
        assertEquals(12_000L, activity.observed_playing_ms)
        assertEquals("session_removed", activity.intervals.single().end_reason)
        assertTrue(machine.snapshot().active_sessions.isEmpty())
    }

    @Test
    fun `21 duplicate callbacks do not double-count`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        machine.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
            nowElapsedMs = timeline.elapsed,
            nowWallMs = timeline.wall,
        )
        machine.onPlaybackChanged("s1", true, "", timeline.elapsed, timeline.wall)
        timeline.advance(12_000)
        machine.close("s1")
        machine.close("s1")

        val activity = machine.activities().single()
        assertEquals(12_000L, activity.observed_playing_ms)
        assertEquals(1, activity.intervals.size)
    }

    @Test
    fun `22 process recreation continues the same logical activity without duplicates`() {
        val first = newMachine()
        first.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        first.checkpoint(timeline.elapsed, timeline.wall)
        val persisted = first.snapshot()

        val second = newMachine(persisted)
        second.recover()
        timeline.advance(3_000)
        second.play("s9", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        second.close("s9")

        val activity = second.activities().single()
        assertEquals(18_000L, activity.observed_playing_ms)
        assertEquals(2, activity.intervals.size)
    }

    @Test
    fun `23 crash recovery never assumes infinite continued playback`() {
        val first = newMachine()
        first.play("s1", "com.spotify.music", "Usseewa")
        val startedWall = timeline.wall
        timeline.advance(MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS)
        first.checkpoint(timeline.elapsed, timeline.wall)
        val persisted = first.snapshot()
        // Process dies; hours pass before the listener reconnects.
        timeline.advance(6 * 60 * 60 * 1000L)

        val second = newMachine(persisted)
        second.recover()

        val interval = second.activities().single().intervals.single()
        assertEquals(MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS, second.activities().single().observed_playing_ms)
        assertEquals(startedWall + MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS, interval.ended_at_ms)
    }

    @Test
    fun `device-wide merge tail with overlap makes resumed a a new activity`() {
        val machine = newMachine()
        machine.play("sA", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.play("sB", "com.google.android.youtube", "Video A")
        timeline.advance(1_000)
        machine.close("sA")
        machine.close("sB")
        timeline.advance(1_000)
        machine.play("sA2", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("sA2")

        val usseewa = machine.activities().filter { it.title == "Usseewa" }
        assertEquals(2, usseewa.size)
    }

    @Test
    fun `continuous a is not split by an overlapping session`() {
        val machine = newMachine()
        machine.play("sA", "com.spotify.music", "Usseewa")
        timeline.advance(4_000)
        machine.play("sB", "com.google.android.youtube", "Video A")
        timeline.advance(4_000)
        machine.close("sB")
        timeline.advance(4_000)
        machine.close("sA")

        val usseewa = machine.activities().single { it.title == "Usseewa" }
        assertEquals(12_000L, usseewa.observed_playing_ms)
        assertEquals(1, usseewa.intervals.size)
    }

    @Test
    fun `sub-threshold tail waits for the same item and crosses the threshold`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        machine.close("s1")
        machine.checkpoint(timeline.elapsed, timeline.wall)
        // Still the merge tail: it may grow.
        timeline.advance(60_000)
        machine.play("s2", "com.spotify.music", "Usseewa")
        timeline.advance(6_000)
        machine.close("s2")

        val activity = machine.activities().single()
        assertEquals(12_000L, activity.observed_playing_ms)
    }

    @Test
    fun `title change while paused does not split the previous interval`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s1")
        machine.onMetadataChanged(
            "s1",
            MediaMetadataFields(title = "Odo"),
            timeline.elapsed,
            timeline.wall,
        )
        machine.play("s1b", "com.spotify.music", "Odo")
        timeline.advance(7_000)
        machine.close("s1b")

        val titles = machine.activities().map { it.title }
        assertEquals(listOf("Usseewa", "Odo"), titles)
        assertEquals(12_000L, machine.activities().single { it.title == "Usseewa" }.observed_playing_ms)
    }

    @Test
    fun `uploaded non-tail activities are pruned but the tail is retained for merging`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s1")
        // Tail still points at Usseewa, so it survives even after upload.
        val spotify = machine.activities().single()
        machine.markUploaded(spotify.intervals.map { it.client_interval_id })
        assertTrue(machine.activities().isNotEmpty())

        machine.play("s2", "com.google.android.youtube", "Video A")
        timeline.advance(12_000)
        machine.close("s2")
        machine.markUploaded(
            machine.activities()
                .filter { it.title == "Video A" }
                .flatMap { activity -> activity.intervals.map { it.client_interval_id } },
        )
        // Youtube is now the tail; the already-acked Spotify item can go.
        assertTrue(machine.activities().none { it.title == "Usseewa" })
        timeline.advance(1_000)
        machine.play("s3", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s3")
        assertEquals(1, machine.activities().count { it.title == "Usseewa" })
    }

    @Test
    fun `forward wall clock jump does not fabricate playback time`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        val startedWall = timeline.wall
        timeline.elapsed += 60_000
        timeline.wall += 6 * 60 * 60 * 1000L
        machine.close("s1")

        val interval = machine.activities().single().intervals.single()
        assertEquals(60_000L, machine.activities().single().observed_playing_ms)
        assertEquals(60_000L, interval.played_ms)
        assertEquals(startedWall + 60_000L, interval.ended_at_ms)
        assertEquals(interval.played_ms, interval.ended_at_ms - interval.started_at_ms)
    }

    @Test
    fun `backward wall clock jump does not remove or create playback time`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        val startedWall = timeline.wall
        timeline.elapsed += 60_000
        timeline.wall -= 6 * 60 * 60 * 1000L
        machine.close("s1")

        val interval = machine.activities().single().intervals.single()
        assertEquals(60_000L, machine.activities().single().observed_playing_ms)
        assertEquals(60_000L, interval.played_ms)
        assertEquals(startedWall + 60_000L, interval.ended_at_ms)
        assertEquals(interval.played_ms, interval.ended_at_ms - interval.started_at_ms)
    }

    @Test
    fun `repeated pause resume keeps every interval locally without a count cap`() {
        val machine = newMachine()
        repeat(200) { index ->
            machine.play("s$index", "com.spotify.music", "Usseewa")
            timeline.advance(11_000)
            machine.close("s$index")
            timeline.advance(1_000)
        }

        val activity = machine.activities().single()
        assertEquals(200, activity.intervals.size)
        assertEquals(200L * 11_000L, activity.observed_playing_ms)
        assertTrue(activity.intervals.all { !it.uploaded })
    }

    @Test
    fun `unacknowledged intervals beyond the request chunk size are never dropped`() {
        val machine = newMachine()
        repeat(MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST + 25) { index ->
            machine.play("s$index", "com.spotify.music", "Usseewa")
            timeline.advance(11_000)
            machine.close("s$index")
            timeline.advance(1_000)
        }

        val activity = machine.activities().single()
        assertEquals(MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST + 25, activity.intervals.size)
        assertEquals(
            MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST + 25,
            activity.intervals.map { it.client_interval_id }.toSet().size,
        )
    }

    @Test
    fun `continuous playing beyond a day keeps one logical activity`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Long Mix")
        timeline.advance(25 * 60 * 60 * 1000L)
        machine.close("s1")

        val activity = machine.activities().single()
        assertEquals(25 * 60 * 60 * 1000L, activity.observed_playing_ms)
        assertEquals(1, activity.intervals.size)
        assertEquals(activity.observed_playing_ms, activity.intervals.single().played_ms)
    }

    @Test
    fun `expired tail intervals are pruned but merge identity survives`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s1")
        val activityId = machine.activities().single().client_activity_id

        timeline.advance(MEDIA_ACTIVITY_LOCAL_RETENTION_MS + 60_000)
        assertTrue(machine.pruneExpired(timeline.wall))

        val pruned = machine.activities().single()
        assertEquals(activityId, pruned.client_activity_id)
        assertEquals(0, pruned.intervals.size)
        assertEquals(0L, pruned.observed_playing_ms)

        // Two seconds merge into the same identity but stay under the threshold.
        machine.play("s2", "com.spotify.music", "Usseewa")
        timeline.advance(2_000)
        machine.close("s2")
        assertTrue(machine.pendingUploads(10).isEmpty())

        machine.play("s3", "com.spotify.music", "Usseewa")
        timeline.advance(8_000)
        machine.close("s3")
        val pending = machine.pendingUploads(10).single()
        assertEquals(activityId, pending.client_activity_id)
        assertEquals(10_000L, pending.observed_playing_ms)
    }

    @Test
    fun `quarantined intervals are excluded from upload but merge identity survives`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s1")
        val activity = machine.activities().single()
        val quarantinedIntervalId = activity.intervals.single().client_interval_id

        machine.quarantineIntervals(listOf(quarantinedIntervalId))

        assertTrue(machine.pendingUploads(10).isEmpty())
        assertFalse(machine.hasPendingUploads())
        val retained = machine.activities().single()
        assertTrue(retained.intervals.single().upload_quarantined)
        assertEquals(activity.client_activity_id, retained.client_activity_id)

        // Later playback on the same package/title is independently uploadable.
        machine.play("s2", "com.spotify.music", "Usseewa")
        timeline.advance(12_000)
        machine.close("s2")

        val pending = machine.pendingUploads(10).single()
        assertEquals(activity.client_activity_id, pending.client_activity_id)
        assertEquals(
            12_000L,
            pending.intervals
                .filter { !it.upload_quarantined && !it.uploaded }
                .sumOf { it.played_ms },
        )
    }

    @Test
    fun `continuous playback rolls into bounded segments without splitting the activity`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Long Mix")
        val segment = MEDIA_ACTIVITY_MAX_INTERVAL_SEGMENT_MS
        val total = 25 * 60 * 60 * 1000L

        // Checkpoint in bounded steps while playback continues.
        var remaining = total
        while (remaining > 0) {
            val step = minOf(remaining, segment)
            timeline.advance(step)
            remaining -= step
            machine.checkpoint(timeline.elapsed, timeline.wall)
        }
        machine.close("s1")

        val activity = machine.activities().single()
        assertEquals(1, machine.activities().size)
        assertEquals(total, activity.observed_playing_ms)
        assertEquals(total, activity.intervals.sumOf { it.played_ms })
        assertTrue(activity.intervals.size >= 25)
        assertTrue(activity.intervals.all { it.played_ms <= segment })

        // Segments are contiguous in monotonic terms: no gap, no overlap.
        val ordered = activity.intervals.sortedBy { it.started_elapsed_ms }
        for (index in 1 until ordered.size) {
            assertEquals(
                ordered[index - 1].started_elapsed_ms!! + ordered[index - 1].played_ms,
                ordered[index].started_elapsed_ms,
            )
        }
    }

    @Test
    fun `ongoing playback becomes uploadable without a pause`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Long Mix")
        timeline.advance(MEDIA_ACTIVITY_MAX_INTERVAL_SEGMENT_MS + 30_000)
        machine.checkpoint(timeline.elapsed, timeline.wall)

        assertTrue(machine.hasPlayingSessions())
        val pending = machine.pendingUploads(10).single()
        assertEquals(MEDIA_ACTIVITY_MAX_INTERVAL_SEGMENT_MS, pending.intervals.single().played_ms)
    }

    @Test
    fun `synthetic multi month playback stays one activity with exact duration`() {
        val machine = newMachine(retentionMs = 365L * 24L * 60L * 60L * 1000L)
        machine.play("s1", "com.spotify.music", "Endless Mix")
        val segment = MEDIA_ACTIVITY_MAX_INTERVAL_SEGMENT_MS
        val total = 31L * 24L * 60L * 60L * 1000L
        var remaining = total
        while (remaining > 0) {
            val step = minOf(remaining, segment)
            timeline.advance(step)
            remaining -= step
            machine.checkpoint(timeline.elapsed, timeline.wall)
        }
        machine.close("s1")

        val activity = machine.activities().single()
        assertEquals(total, activity.observed_playing_ms)
        assertEquals(total, activity.intervals.sumOf { it.played_ms })
        assertTrue(activity.intervals.size >= 744)
        assertTrue(activity.intervals.all { it.played_ms <= segment })
    }

    @Test
    fun `untrusted intervals never upload until reprojected`() {
        val machine = newMachine()
        machine.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
            nowElapsedMs = timeline.elapsed,
            nowWallMs = timeline.wall,
            wallTrusted = false,
        )
        timeline.advance(12_000)
        machine.onPlaybackChanged(
            "s1",
            playing = false,
            endReason = "paused",
            nowElapsedMs = timeline.elapsed,
            nowWallMs = timeline.wall,
            wallTrusted = false,
        )
        assertFalse(machine.hasPendingUploads())

        // A trusted anchor arrives: all monotonic intervals reproject at once.
        val anchorWall = timeline.wall + 5 * 60_000L
        val anchorElapsed = timeline.elapsed
        machine.reprojectIntervals(
            project = { elapsed -> anchorWall + (elapsed - anchorElapsed) },
            trustedNowMs = anchorWall,
        )

        assertTrue(machine.hasPendingUploads())
        val interval = machine.activities().single().intervals.single()
        assertTrue(interval.wall_trusted)
        assertEquals(anchorWall - 12_000L, interval.started_at_ms)
        assertEquals(12_000L, interval.played_ms)
    }

    @Test
    fun `unanchored previous-boot intervals are discarded not fabricated`() {
        val machine = newMachine()
        machine.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
            nowElapsedMs = 30_000L,
            nowWallMs = timeline.wall,
            wallTrusted = false,
        )
        timeline.advance(12_000)
        machine.onPlaybackChanged(
            "s1",
            playing = false,
            endReason = "paused",
            nowElapsedMs = 42_000L,
            nowWallMs = timeline.wall,
            wallTrusted = false,
        )

        // The new boot's elapsed clock is already far past the old coordinate
        // (30s <= 5m), so only the boot identity can detect the reboot.
        bootId = 2L
        machine.reprojectIntervals(
            project = { elapsed -> timeline.wall + elapsed },
            trustedNowMs = timeline.wall,
            currentBootId = 2L,
        )

        val activity = machine.activities().single()
        assertTrue(activity.intervals.isEmpty())
        assertEquals(0L, activity.observed_playing_ms)
        assertFalse(machine.hasPendingUploads())
    }

    @Test
    fun `same-boot interval at a lower elapsed coordinate still projects`() {
        val machine = newMachine()
        machine.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
            nowElapsedMs = 30_000L,
            nowWallMs = timeline.wall,
            wallTrusted = false,
        )
        timeline.advance(12_000)
        machine.onPlaybackChanged(
            "s1",
            playing = false,
            endReason = "paused",
            nowElapsedMs = 42_000L,
            nowWallMs = timeline.wall,
            wallTrusted = false,
        )

        // Same boot: current elapsed is far ahead of the interval coordinate,
        // which must still project normally.
        val anchorWall = timeline.wall + 5 * 60_000L
        val anchorElapsed = 300_000L
        machine.reprojectIntervals(
            project = { elapsed -> anchorWall + (elapsed - anchorElapsed) },
            trustedNowMs = anchorWall,
            currentBootId = bootId,
        )

        val interval = machine.activities().single().intervals.single()
        assertTrue(interval.wall_trusted)
        assertEquals(anchorWall + 30_000L - anchorElapsed, interval.started_at_ms)
        assertEquals(12_000L, interval.played_ms)
    }

    @Test
    fun `previous-boot intervals already trusted keep their UTC values`() {
        val machine = newMachine()
        machine.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
            nowElapsedMs = timeline.elapsed,
            nowWallMs = timeline.wall,
            wallTrusted = true,
        )
        timeline.advance(12_000)
        machine.onPlaybackChanged(
            "s1",
            playing = false,
            endReason = "paused",
            nowElapsedMs = timeline.elapsed,
            nowWallMs = timeline.wall,
            wallTrusted = true,
        )
        val before = machine.activities().single().intervals.single()

        bootId = 2L
        machine.reprojectIntervals(
            project = { null },
            trustedNowMs = timeline.wall + 60_000L,
            currentBootId = 2L,
        )

        val after = machine.activities().single().intervals.single()
        assertTrue(after.wall_trusted)
        assertEquals(before.started_at_ms, after.started_at_ms)
        assertEquals(before.ended_at_ms, after.ended_at_ms)
    }

    @Test
    fun `quarantined time does not satisfy the upload threshold`() {
        // Uploaded 12s + new 2s: the server already owns 12s, so 2s may upload.
        val uploadedMachine = newMachine()
        uploadedMachine.play("s1", "com.spotify.music", "Track A")
        timeline.advance(12_000)
        uploadedMachine.close("s1")
        val uploadedInterval = uploadedMachine.activities().single().intervals.single()
        uploadedMachine.markUploaded(listOf(uploadedInterval.client_interval_id))
        uploadedMachine.play("s2", "com.spotify.music", "Track A")
        timeline.advance(2_000)
        uploadedMachine.close("s2")
        assertTrue(uploadedMachine.hasPendingUploads())

        // Quarantined 12s + new 2s: only 2s is representable, so no upload.
        val quarantinedMachine = newMachine()
        quarantinedMachine.play("s1", "com.spotify.music", "Track A")
        timeline.advance(12_000)
        quarantinedMachine.close("s1")
        val quarantinedInterval = quarantinedMachine.activities().single().intervals.single()
        quarantinedMachine.quarantineIntervals(listOf(quarantinedInterval.client_interval_id))
        quarantinedMachine.play("s2", "com.spotify.music", "Track A")
        timeline.advance(2_000)
        quarantinedMachine.close("s2")
        assertFalse(quarantinedMachine.hasPendingUploads())

        // Quarantined 12s + new 10s: the new valid interval reaches 10s.
        quarantinedMachine.play("s3", "com.spotify.music", "Track A")
        timeline.advance(10_000)
        quarantinedMachine.close("s3")
        assertTrue(quarantinedMachine.hasPendingUploads())
        val pending = quarantinedMachine.pendingUploads(10).single()
        assertEquals(
            12_000L,
            pending.intervals
                .filter { !it.upload_quarantined && !it.uploaded }
                .sumOf { it.played_ms },
        )
    }

    @Test
    fun `snapshot round-trips through serialization`() {
        val machine = newMachine()
        machine.play("s1", "com.spotify.music", "Usseewa", metadata = MediaMetadataFields(title = "Usseewa", creator = "Ado"))
        timeline.advance(12_000)
        machine.checkpoint(timeline.elapsed, timeline.wall)
        val encoded = Json.encodeToString(machine.snapshot())
        val decoded = Json.decodeFromString<MediaActivityStoreState>(encoded)

        assertEquals(machine.snapshot(), decoded)
    }

    private class Timeline {
        var elapsed: Long = 0L
        var wall: Long = 1_700_000_000_000L

        fun advance(ms: Long) {
            elapsed += ms
            wall += ms
        }
    }
}