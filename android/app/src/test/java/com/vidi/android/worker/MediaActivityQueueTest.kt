package com.vidi.android.worker

import com.vidi.android.data.local.MediaActivityPersistence
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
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

        val activityId = runtime.pendingUploads(10).single().client_activity_id
        assertTrue(runtime.markUploaded(listOf(activityId)))
        assertFalse(runtime.markUploaded(listOf(activityId)))
        assertTrue(runtime.pendingUploads(10).isEmpty())
        // Replaying the same successful response never duplicates state.
        assertFalse(runtime.markUploaded(listOf(activityId)))
        assertEquals(1, persistence.state.activities.size)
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

    private companion object {
        const val WALL = 1_700_000_000_000L
    }
}