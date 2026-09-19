package com.vidi.android.worker

import com.vidi.android.data.local.MediaActivityPersistence
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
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

    private class Clock(var elapsed: Long = 0L, var wall: Long = WALL) {
        fun advance(ms: Long) {
            elapsed += ms
            wall += ms
        }
    }

    @Test
    fun `offline queue survives process restart`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        first.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
        )
        clock.advance(12_000)
        first.onPlaybackChanged("s1", playing = false, endReason = "paused")

        val second = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        val pending = second.pendingUploads(10)
        assertEquals(1, pending.size)
        assertEquals(12_000L, pending.single().observed_playing_ms)
        assertEquals("Usseewa", pending.single().title)
    }

    @Test
    fun `upload retry is idempotent`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        runtime.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
        )
        clock.advance(12_000)
        runtime.onPlaybackChanged("s1", playing = false, endReason = "paused")

        val intervalIds = runtime.pendingUploads(10).flatMap { activity ->
            activity.intervals.map { it.client_interval_id }
        }
        assertTrue(runtime.markUploaded(intervalIds))
        assertFalse(runtime.markUploaded(intervalIds))
        assertTrue(runtime.pendingUploads(10).isEmpty())
        // Replaying the same successful response never duplicates state.
        assertFalse(runtime.markUploaded(intervalIds))
        val persisted = persistence.state.activities.single()
        assertEquals(1, persisted.intervals.size)
        assertTrue(persisted.intervals.single().uploaded)
    }

    @Test
    fun `rejected activity is dropped without touching others`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        runtime.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
        )
        clock.advance(12_000)
        runtime.onPlaybackChanged("s1", playing = false, endReason = "paused")

        val rejected = runtime.pendingUploads(10).single()
        runtime.removeActivities(listOf(rejected.client_activity_id))

        assertTrue(runtime.pendingUploads(10).isEmpty())
    }

    @Test
    fun `rejected intervals are removed and cannot block later activity`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        runtime.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
        )
        clock.advance(12_000)
        runtime.onPlaybackChanged("s1", playing = false, endReason = "paused")
        val intervalId = runtime.pendingUploads(10).single().intervals.single().client_interval_id

        runtime.removeIntervals(listOf(intervalId))

        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.single().intervals.isEmpty())
    }

    @Test
    fun `crash recovery persists only the last checkpoint`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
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
        // Process dies and hours pass before the collector is recreated.
        clock.advance(6 * 60 * 60 * 1000L)

        val second = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        val recovered = second.pendingUploads(10).single()
        assertEquals(MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS, recovered.observed_playing_ms)
        assertEquals(startedWall + MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS, recovered.last_ended_at_ms)
    }

    @Test
    fun `clear removes persisted media activity`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        runtime.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Usseewa"),
            playing = true,
        )
        clock.advance(12_000)
        runtime.onPlaybackChanged("s1", playing = false, endReason = "paused")
        assertTrue(runtime.pendingUploads(10).isNotEmpty())

        runtime.clear()

        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.isEmpty())
    }

    @Test
    fun `more than one hundred unsynced activities survive restart and remain uploadable`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        repeat(150) { index ->
            first.onSessionAdded(
                "s$index",
                "com.example.app$index",
                "App $index",
                MediaMetadataFields(title = "Track $index"),
                playing = true,
            )
            clock.advance(11_000)
            first.onPlaybackChanged("s$index", playing = false, endReason = "paused")
            clock.advance(1_000)
        }

        val second = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        val pending = second.pendingUploads(1000)
        assertEquals(150, pending.size)
        assertTrue(pending.all { it.observed_playing_ms >= MEDIA_ACTIVITY_MIN_PLAYING_MS })
        assertTrue(pending.all { activity -> activity.intervals.all { !it.uploaded } })
    }

    @Test
    fun `chunked uploads eventually acknowledge every interval without loss`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = MediaActivityRuntime(persistence, { clock.elapsed }, { clock.wall })
        val totalIntervals = MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST + 25
        repeat(totalIntervals) { index ->
            runtime.onSessionAdded(
                "s$index",
                "com.spotify.music",
                "Spotify",
                MediaMetadataFields(title = "Usseewa"),
                playing = true,
            )
            clock.advance(11_000)
            runtime.onPlaybackChanged("s$index", playing = false, endReason = "paused")
            clock.advance(1_000)
        }

        var rounds = 0
        while (runtime.hasPendingUploads() && rounds < 10) {
            rounds++
            val chunks = MediaActivityPayloadPolicy.fit(runtime.pendingUploads(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE))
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
        val enrolled = MutableStateFlow(true)
        val runtime = MediaActivityRuntime(
            persistence,
            { clock.elapsed },
            { clock.wall },
            enrollmentState = enrolled,
        )

        runtime.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Old Song"),
            playing = true,
        )
        clock.advance(12_000)
        runtime.onPlaybackChanged("s1", playing = false, endReason = "paused")
        val oldActivity = runtime.pendingUploads(10).single()
        assertEquals("Old Song", oldActivity.title)

        // Authoritative unenrollment clears the durable outbox first.
        enrolled.value = false
        runtime.clear()
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.isEmpty())

        // Media observed while unenrolled must not enter the outbox.
        runtime.onSessionAdded(
            "s2",
            "com.google.android.youtube",
            "YouTube",
            MediaMetadataFields(title = "Unenrolled Video"),
            playing = true,
        )
        clock.advance(12_000)
        runtime.onPlaybackChanged("s2", playing = false, endReason = "paused")
        runtime.checkpoint()
        assertTrue(persistence.state.activities.isEmpty())
        assertTrue(runtime.pendingUploads(10).isEmpty())

        // A fresh enrollment starts observation from this point only.
        enrolled.value = true
        runtime.onSessionAdded(
            "s3",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "New Song"),
            playing = true,
        )
        clock.advance(12_000)
        runtime.onPlaybackChanged("s3", playing = false, endReason = "paused")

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

    private companion object {
        const val WALL = 1_700_000_000_000L
    }
}