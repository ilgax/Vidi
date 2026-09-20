package com.vidi.android.worker

import com.vidi.android.data.local.EnrollmentIdentity
import com.vidi.android.data.local.MediaActivityPersistence
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class MediaActivityQueueTest {
    private class FakePersistence : MediaActivityPersistence {
        var state: MediaActivityStoreState = MediaActivityStoreState()
            private set

        override suspend fun load(): MediaActivityStoreState = state

        override suspend fun save(state: MediaActivityStoreState) {
            this.state = state
        }

        override suspend fun clear() {
            state = MediaActivityStoreState()
        }
    }

    private inner class FakeEnrollmentSource(
        initial: EnrollmentIdentity? = EnrollmentIdentity("token-A", "generation-A"),
    ) : MediaActivityEnrollmentSource {
        val state = MutableStateFlow(initial)
        override suspend fun current(): EnrollmentIdentity? = state.value
        override val active = state.map { it != null }
    }

    private class Clock(var elapsed: Long = 0L, var wall: Long = WALL) {
        fun advance(ms: Long) {
            elapsed += ms
            wall += ms
        }
    }

    private fun runtime(
        persistence: MediaActivityPersistence,
        clock: Clock,
        source: MediaActivityEnrollmentSource = StaticEnrollmentSource(
            EnrollmentIdentity("token-A", "generation-A"),
        ),
    ) = MediaActivityRuntime(
        persistence,
        { clock.elapsed },
        { clock.wall },
        enrollmentSource = source,
    )

    private suspend fun recordPlaying(
        runtime: MediaActivityRuntime,
        key: String,
        packageName: String,
        title: String,
        durationMs: Long,
        clock: Clock,
    ) {
        runtime.onSessionAdded(
            key,
            packageName,
            packageName,
            MediaMetadataFields(title = title),
            playing = true,
        )
        clock.advance(durationMs)
        runtime.onPlaybackChanged(key, playing = false, endReason = "paused")
    }

    @Test
    fun `offline queue survives process restart`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = runtime(persistence, clock)
        recordPlaying(first, "s1", "com.spotify.music", "Usseewa", 12_000, clock)

        val second = runtime(persistence, clock)
        val pending = second.pendingUploads(10)
        assertEquals(1, pending.size)
        assertEquals(12_000L, pending.single().observed_playing_ms)
        assertEquals("Usseewa", pending.single().title)
    }

    @Test
    fun `upload retry is idempotent`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)

        val intervalIds = runtime.pendingUploads(10).flatMap { activity ->
            activity.intervals.map { it.client_interval_id }
        }
        assertTrue(runtime.markUploaded(intervalIds))
        assertFalse(runtime.markUploaded(intervalIds))
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertFalse(runtime.markUploaded(intervalIds))
        val persisted = persistence.state.activities.single()
        assertEquals(1, persisted.intervals.size)
        assertTrue(persisted.intervals.single().uploaded)
    }

    @Test
    fun `rejected activity is dropped without touching others`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)

        val rejected = runtime.pendingUploads(10).single()
        runtime.removeActivities(listOf(rejected.client_activity_id))

        assertTrue(runtime.pendingUploads(10).isEmpty())
    }

    @Test
    fun `rejected intervals are removed and cannot block later activity`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        val intervalId = runtime.pendingUploads(10).single().intervals.single().client_interval_id

        runtime.removeIntervals(listOf(intervalId))

        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.single().intervals.isEmpty())
    }

    @Test
    fun `quarantined activity is preserved but cannot block later activity`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Bad Batch", 12_000, clock)
        val quarantined = runtime.pendingUploads(10).single()
        runtime.quarantineActivities(listOf(quarantined.client_activity_id))

        recordPlaying(runtime, "s2", "com.google.android.youtube", "Video A", 12_000, clock)
        val pending = runtime.pendingUploads(10)
        assertEquals(listOf("Video A"), pending.map { it.title })
        assertTrue(
            persistence.state.activities.any {
                it.client_activity_id == quarantined.client_activity_id &&
                    it.quarantined &&
                    it.intervals.isNotEmpty()
            },
        )
    }

    @Test
    fun `crash recovery persists only the last checkpoint`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = runtime(persistence, clock)
        first.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
        )
        val startedWall = clock.wall
        clock.advance(MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS)
        first.checkpoint()
        clock.advance(6 * 60 * 60 * 1000L)

        val second = runtime(persistence, clock)
        val recovered = second.pendingUploads(10).single()
        assertEquals(MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS, recovered.observed_playing_ms)
        assertEquals(startedWall + MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS, recovered.last_ended_at_ms)
    }

    @Test
    fun `clear removes persisted media activity`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        assertTrue(runtime.pendingUploads(10).isNotEmpty())

        runtime.clear()

        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.isEmpty())
    }

    @Test
    fun `more than one hundred unsynced activities survive restart and remain uploadable`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = runtime(persistence, clock)
        repeat(150) { index ->
            recordPlaying(
                first,
                "s$index",
                "com.example.app$index",
                "Track $index",
                11_000,
                clock,
            )
            clock.advance(1_000)
        }

        val second = runtime(persistence, clock)
        val pending = second.pendingUploads(1000)
        assertEquals(150, pending.size)
        assertTrue(pending.all { it.observed_playing_ms >= MEDIA_ACTIVITY_MIN_PLAYING_MS })
        assertTrue(pending.all { activity -> activity.intervals.all { !it.uploaded } })
    }

    @Test
    fun `chunked uploads eventually acknowledge every interval without loss`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        val totalIntervals = MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST + 25
        repeat(totalIntervals) { index ->
            recordPlaying(runtime, "s$index", "com.spotify.music", "Usseewa", 11_000, clock)
            clock.advance(1_000)
        }

        var rounds = 0
        while (runtime.hasPendingUploads() && rounds < 10) {
            rounds++
            val chunks = MediaActivityPayloadPolicy.fit(
                runtime.pendingUploads(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE),
            )
            assertTrue("fit must always make progress", chunks.isNotEmpty())
            runtime.markUploaded(chunks.flatMap { chunk -> chunk.intervals.map { it.client_interval_id } })
        }

        assertFalse(runtime.hasPendingUploads())
        val activity = persistence.state.activities.single()
        assertEquals(totalIntervals, activity.intervals.size)
        assertTrue(activity.intervals.all { it.uploaded })
    }

    @Test
    fun `unenrolled runtime records nothing and never leaks into a fresh enrollment`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val source = FakeEnrollmentSource()
        val runtime = runtime(persistence, clock, source)

        recordPlaying(runtime, "s1", "com.spotify.music", "Old Song", 12_000, clock)
        val oldActivity = runtime.pendingUploads(10).single()
        assertEquals("Old Song", oldActivity.title)

        source.state.value = null
        runtime.clear()
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.isEmpty())

        // Media observed while unenrolled must not enter the outbox.
        recordPlaying(runtime, "s2", "com.google.android.youtube", "Unenrolled Video", 12_000, clock)
        runtime.checkpoint()
        assertTrue(persistence.state.activities.isEmpty())
        assertTrue(runtime.pendingUploads(10).isEmpty())

        source.state.value = EnrollmentIdentity("token-B", "generation-B")
        recordPlaying(runtime, "s3", "com.spotify.music", "New Song", 12_000, clock)

        val pending = runtime.pendingUploads(10)
        assertEquals(1, pending.size)
        assertEquals("New Song", pending.single().title)
        assertNotEquals(oldActivity.client_activity_id, pending.single().client_activity_id)
        assertTrue(
            persistence.state.activities.none {
                it.title == "Old Song" || it.title == "Unenrolled Video"
            },
        )
    }

    @Test
    fun `captured batch is never sent under a later enrollment`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val source = FakeEnrollmentSource(EnrollmentIdentity("token-A", "generation-A"))
        val runtime = runtime(persistence, clock, source)
        recordPlaying(runtime, "s1", "com.spotify.music", "Old Song", 12_000, clock)

        val session = MediaActivityUploadSession(runtime)
        val prepared = session.prepare(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE, MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST)
        assertNotNull(prepared)
        assertEquals("generation-A", prepared!!.enrollment.generation)

        // Authoritative unenrollment and a fresh enrollment that reuses the
        // same signed token payload but a new generation.
        source.state.value = null
        runtime.clear()
        source.state.value = EnrollmentIdentity("token-A", "generation-B")

        assertNull(session.confirm(prepared))
        // B starts clean and uploads its own media normally.
        recordPlaying(runtime, "s2", "com.google.android.youtube", "New Video", 12_000, clock)
        val preparedB = session.prepare(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE, MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST)
        assertNotNull(preparedB)
        assertEquals("generation-B", preparedB!!.enrollment.generation)
        assertNotNull(session.confirm(preparedB))
    }

    @Test
    fun `worker starting after unenrollment sees no work`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val source = FakeEnrollmentSource()
        val runtime = runtime(persistence, clock, source)
        recordPlaying(runtime, "s1", "com.spotify.music", "Old Song", 12_000, clock)

        source.state.value = null
        runtime.clear()

        val session = MediaActivityUploadSession(runtime)
        assertNull(session.prepare(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE, MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST))
    }

    @Test
    fun `fresh enrollment with a reactivated token never inherits old telemetry`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val source = FakeEnrollmentSource(EnrollmentIdentity("shared-token", "generation-A"))
        val runtime = runtime(persistence, clock, source)
        recordPlaying(runtime, "s1", "com.spotify.music", "Old Song", 12_000, clock)
        assertTrue(runtime.pendingUploads(10).isNotEmpty())

        // Re-enrollment can reuse the device row and signed token payload; the
        // generation still changes, so the outbox must be discarded.
        source.state.value = EnrollmentIdentity("shared-token", "generation-B")

        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.isEmpty())
        recordPlaying(runtime, "s2", "com.spotify.music", "New Song", 12_000, clock)
        assertEquals("New Song", runtime.pendingUploads(10).single().title)
    }

    @Test
    fun `sequential same activity across a backward wall correction totals actual playing time`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        // Device wall clock is corrected backward five minutes.
        clock.wall -= 5 * 60_000L
        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        val activity = persistence.state.activities.single()
        assertEquals(20 * 60_000L, activity.observed_playing_ms)
        val intervals = activity.intervals.sortedBy { it.started_at_ms }
        assertEquals(20 * 60_000L, intervals.sumOf { it.played_ms })
        assertTrue(
            "sequential intervals must never falsely overlap",
            intervals[1].started_at_ms >= intervals[0].ended_at_ms,
        )
    }

    @Test
    fun `sequential different apps across a backward wall correction stay disjoint`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Track", 10 * 60_000L, clock)

        clock.wall -= 5 * 60_000L
        recordPlaying(runtime, "s2", "com.google.android.youtube", "Video", 10 * 60_000L, clock)

        val spotify = persistence.state.activities.single { it.package_name == "com.spotify.music" }
        val youtube = persistence.state.activities.single { it.package_name == "com.google.android.youtube" }
        assertEquals(10 * 60_000L, spotify.observed_playing_ms)
        assertEquals(10 * 60_000L, youtube.observed_playing_ms)
        assertTrue(youtube.first_started_at_ms >= spotify.last_ended_at_ms)
    }

    @Test
    fun `forward wall correction between intervals keeps actual playing time`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        clock.wall += 5 * 60_000L
        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        val activity = persistence.state.activities.single()
        assertEquals(20 * 60_000L, activity.observed_playing_ms)
        val intervals = activity.intervals.sortedBy { it.started_at_ms }
        assertEquals(20 * 60_000L, intervals.sumOf { it.played_ms })
        assertTrue(intervals[1].started_at_ms >= intervals[0].ended_at_ms)
    }

    @Test
    fun `concurrent sessions across a wall correction keep their overlap`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        runtime.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Track"),
            playing = true,
        )
        clock.advance(60_000)
        clock.wall -= 5 * 60_000L
        runtime.onSessionAdded(
            "s2",
            "com.google.android.youtube",
            "YouTube",
            MediaMetadataFields(title = "Video"),
            playing = true,
        )
        clock.advance(10 * 60_000L)
        runtime.onPlaybackChanged("s2", playing = false, endReason = "paused")
        clock.advance(60_000)
        runtime.onPlaybackChanged("s1", playing = false, endReason = "paused")

        val spotify = persistence.state.activities.single { it.package_name == "com.spotify.music" }
        val youtube = persistence.state.activities.single { it.package_name == "com.google.android.youtube" }
        assertEquals(12 * 60_000L, spotify.observed_playing_ms)
        assertEquals(10 * 60_000L, youtube.observed_playing_ms)
        assertTrue(
            "concurrent sessions must still overlap",
            youtube.first_started_at_ms < spotify.last_ended_at_ms,
        )
    }

    @Test
    fun `process recreation with persisted timebase continues without false overlap`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = runtime(persistence, clock)
        recordPlaying(first, "s1", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)
        clock.wall -= 5 * 60_000L
        first.checkpoint()
        assertNotNull(persistence.state.timebase)

        val second = runtime(persistence, clock)
        recordPlaying(second, "s2", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        val activity = persistence.state.activities.single()
        assertEquals(20 * 60_000L, activity.observed_playing_ms)
        val intervals = activity.intervals.sortedBy { it.started_at_ms }
        assertTrue(intervals[1].started_at_ms >= intervals[0].ended_at_ms)
    }

    @Test
    fun `expired merge-tail intervals are pruned and cannot satisfy the threshold`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        val activity = runtime.pendingUploads(10).single()
        runtime.markUploaded(activity.intervals.map { it.client_interval_id })

        // More than the default activity retention passes with no other media.
        clock.advance(MEDIA_ACTIVITY_LOCAL_RETENTION_MS + 60_000)
        runtime.checkpoint()

        val pruned = persistence.state.activities.single()
        assertEquals(activity.client_activity_id, pruned.client_activity_id)
        assertEquals(0, pruned.intervals.size)
        assertEquals(0L, pruned.observed_playing_ms)

        // A new two-second interval merges into the same identity but cannot upload.
        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 2_000, clock)
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertEquals(activity.client_activity_id, persistence.state.activities.single().client_activity_id)

        // Eight more retained seconds cross the threshold.
        recordPlaying(runtime, "s3", "com.spotify.music", "Usseewa", 8_000, clock)
        val pending = runtime.pendingUploads(10).single()
        assertEquals(activity.client_activity_id, pending.client_activity_id)
        assertEquals(10_000L, pending.observed_playing_ms)
    }

    @Test
    fun `offline activity older than retention is not uploaded on reconnect`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        assertTrue(runtime.pendingUploads(10).isNotEmpty())

        clock.advance(MEDIA_ACTIVITY_LOCAL_RETENTION_MS + 60_000)
        // Inspecting pending work on reconnect prunes expired telemetry even
        // though no new MediaSession event occurred.
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.single().intervals.isEmpty())
    }

    @Test
    fun `continuous playing beyond a day is retained as one logical activity`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        val twentyFiveHours = 25 * 60 * 60 * 1000L
        recordPlaying(runtime, "s1", "com.spotify.music", "Long Mix", twentyFiveHours, clock)

        val activity = persistence.state.activities.single()
        assertEquals(1, persistence.state.activities.size)
        assertEquals(twentyFiveHours, activity.observed_playing_ms)
        assertEquals(1, activity.intervals.size)
        assertEquals(twentyFiveHours, activity.intervals.single().played_ms)
        assertEquals(activity.observed_playing_ms, activity.intervals.single().played_ms)
    }

    @Test
    fun `explicit rejected interval removes only that interval`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 6_000, clock)
        clock.advance(1_000)
        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 6_000, clock)
        val activity = runtime.pendingUploads(10).single()
        val rejected = activity.intervals.first().client_interval_id
        val retained = activity.intervals.last().client_interval_id

        runtime.removeIntervals(listOf(rejected))

        val updated = persistence.state.activities.single()
        assertEquals(1, updated.intervals.size)
        assertEquals(retained, updated.intervals.single().client_interval_id)
        assertEquals(6_000L, updated.observed_playing_ms)
    }

    @Test
    fun `explicit rejected activity removes only that logical activity`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        recordPlaying(runtime, "s2", "com.google.android.youtube", "Video A", 12_000, clock)
        val spotify = runtime.pendingUploads(10).single { it.package_name == "com.spotify.music" }

        runtime.removeActivities(listOf(spotify.client_activity_id))

        val pending = runtime.pendingUploads(10)
        assertEquals(1, pending.size)
        assertEquals("com.google.android.youtube", pending.single().package_name)
    }

    private companion object {
        const val WALL = 1_700_000_000_000L
    }
}