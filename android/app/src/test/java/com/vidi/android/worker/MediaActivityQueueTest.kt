package com.vidi.android.worker

import com.vidi.android.data.local.EnrollmentIdentity
import com.vidi.android.data.local.MediaActivityPersistence
import java.time.Instant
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

    private class FakeBootIdProvider(var value: Long = 1L) : BootIdProvider {
        override fun current(): Long = value
    }

    private inner class FakeTrustedAnchorSource(
        private val clock: Clock,
        private val boot: FakeBootIdProvider,
        var enabled: Boolean = true,
        var serverTimeMs: Long? = null,
    ) : MediaTrustedAnchorSource {
        override suspend fun current(): TrustedPolicyClock.Anchor? {
            if (!enabled) return null
            return TrustedPolicyClock.Anchor(
                serverTime = Instant.ofEpochMilli(serverTimeMs ?: clock.wall),
                elapsedRealtimeMillis = clock.elapsed,
                bootId = boot.value,
            )
        }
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
        trustedSource: MediaTrustedAnchorSource? = null,
        boot: FakeBootIdProvider = FakeBootIdProvider(),
    ) = MediaActivityRuntime(
        persistence,
        { clock.elapsed },
        { clock.wall },
        enrollmentSource = source,
        trustedAnchorSource = trustedSource ?: FakeTrustedAnchorSource(clock, boot),
        bootIdProvider = { boot.value },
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

    @Test
    fun `quarantined interval does not poison later same-title playback`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Track A", 12_000, clock)
        val activity = runtime.pendingUploads(10).single()
        val failingIntervalId = activity.intervals.single().client_interval_id

        runtime.quarantineIntervals(listOf(failingIntervalId))
        assertTrue(runtime.pendingUploads(10).isEmpty())
        // The quarantined material is retained for diagnostics.
        assertTrue(persistence.state.activities.single().intervals.single().upload_quarantined)

        // Continues on the same package/title merge identity.
        recordPlaying(runtime, "s2", "com.spotify.music", "Track A", 12_000, clock)

        val pending = runtime.pendingUploads(10).single()
        assertEquals(activity.client_activity_id, pending.client_activity_id)
        assertEquals(
            1,
            pending.intervals.count { !it.upload_quarantined && !it.uploaded },
        )
    }

    @Test
    fun `valid activity is not quarantined by a sibling failure`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Failing", 12_000, clock)
        recordPlaying(runtime, "s2", "com.google.android.youtube", "Good Video", 12_000, clock)
        val failing = runtime.pendingUploads(10).single { it.title == "Failing" }
        runtime.quarantineIntervals(failing.intervals.map { it.client_interval_id })

        val pending = runtime.pendingUploads(10)
        assertEquals(listOf("Good Video"), pending.map { it.title })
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
        val source = FakeEnrollmentSource(EnrollmentIdentity("shared-token", "generation-A"))
        val runtime = runtime(persistence, clock, source)
        recordPlaying(runtime, "s1", "com.spotify.music", "Old Song", 12_000, clock)

        val session = MediaActivityUploadSession(runtime)
        val prepared = session.prepare(MEDIA_ACTIVITY_UPLOAD_BATCH_SIZE, MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST)
        assertNotNull(prepared)
        assertEquals("generation-A", prepared!!.enrollment.generation)

        // Authoritative unenrollment and a fresh enrollment that reuses the
        // same signed token payload but a new server generation.
        source.state.value = null
        runtime.clear()
        source.state.value = EnrollmentIdentity("shared-token", "generation-B")

        assertNull(session.confirm(prepared))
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
    fun `reactivated enrollment never inherits old telemetry`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val source = FakeEnrollmentSource(EnrollmentIdentity("shared-token", "generation-A"))
        val runtime = runtime(persistence, clock, source)
        recordPlaying(runtime, "s1", "com.spotify.music", "Old Song", 12_000, clock)
        assertTrue(runtime.pendingUploads(10).isNotEmpty())

        source.state.value = EnrollmentIdentity("shared-token", "generation-B")

        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.isEmpty())
        recordPlaying(runtime, "s2", "com.spotify.music", "New Song", 12_000, clock)
        assertEquals("New Song", runtime.pendingUploads(10).single().title)
    }

    // ── Trusted timestamp projection ─────────────────────────────────────

    @Test
    fun `sequential same activity across a backward wall correction totals actual playing time`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        // Device wall clock corrected backward one hour.
        clock.wall -= 60 * 60_000L
        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        val activity = persistence.state.activities.single()
        assertEquals(20 * 60_000L, activity.observed_playing_ms)
        val intervals = activity.intervals.sortedBy { it.started_at_ms }
        assertEquals(20 * 60_000L, intervals.sumOf { it.played_ms })
        assertTrue(intervals[1].started_at_ms >= intervals[0].ended_at_ms)
    }

    @Test
    fun `sequential same activity across a forward wall correction totals actual playing time`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        clock.wall += 60 * 60_000L
        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        val activity = persistence.state.activities.single()
        assertEquals(20 * 60_000L, activity.observed_playing_ms)
        val intervals = activity.intervals.sortedBy { it.started_at_ms }
        assertEquals(20 * 60_000L, intervals.sumOf { it.played_ms })
        assertTrue(intervals[1].started_at_ms >= intervals[0].ended_at_ms)
    }

    @Test
    fun `concurrent sessions across a backward wall correction keep their overlap`() = runBlocking {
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
        clock.wall -= 60 * 60_000L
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
        assertTrue(youtube.first_started_at_ms < spotify.last_ended_at_ms)
    }

    @Test
    fun `concurrent sessions across a forward wall correction keep their overlap`() = runBlocking {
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
        clock.wall += 60 * 60_000L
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
        assertTrue(youtube.first_started_at_ms < spotify.last_ended_at_ms)
    }

    @Test
    fun `clock jump forward one day then restored still uploads valid timestamps`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val trueStart = clock.wall
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)

        // Student sets the clock one day forward, then restores it.
        clock.wall += 24 * 60 * 60_000L
        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 12_000, clock)
        clock.wall -= 24 * 60 * 60_000L
        recordPlaying(runtime, "s3", "com.spotify.music", "Usseewa", 12_000, clock)

        val pending = runtime.pendingUploads(10).single()
        assertEquals(36_000L, pending.observed_playing_ms)
        assertTrue(pending.last_ended_at_ms >= trueStart)
        assertTrue(pending.last_ended_at_ms <= clock.wall + 1_000)
    }

    @Test
    fun `process recreation keeps projected intervals consistent`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val first = runtime(persistence, clock)
        recordPlaying(first, "s1", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)
        clock.wall -= 5 * 60_000L
        first.checkpoint()

        val second = runtime(persistence, clock)
        recordPlaying(second, "s2", "com.spotify.music", "Usseewa", 10 * 60_000L, clock)

        val activity = persistence.state.activities.single()
        assertEquals(20 * 60_000L, activity.observed_playing_ms)
        val intervals = activity.intervals.sortedBy { it.started_at_ms }
        assertTrue(
            "intervals=$intervals activity=$activity",
            intervals[1].started_at_ms >= intervals[0].ended_at_ms,
        )
    }

    @Test
    fun `reboot discards unanchored previous-boot intervals, never fabricates UTC`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val boot = FakeBootIdProvider(1L)
        clock.elapsed = 30_000L
        val trusted = FakeTrustedAnchorSource(clock, boot, enabled = false)
        val runtime = runtime(persistence, clock, trustedSource = trusted, boot = boot)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        assertTrue(runtime.pendingUploads(10).isEmpty())

        // Reboot where the old coordinate (30s) is far below the new boot's
        // elapsed clock: only boot identity can detect this.
        boot.value = 2L
        clock.elapsed = 300_000L
        clock.wall = 1_700_000_000_000L
        runtime.updateTrustedAnchor(
            TrustedPolicyClock.Anchor(
                serverTime = Instant.ofEpochMilli(clock.wall),
                elapsedRealtimeMillis = clock.elapsed,
                bootId = 2L,
            ),
        )

        assertTrue(runtime.pendingUploads(10).isEmpty())
        val activity = persistence.state.activities.single()
        assertTrue(activity.intervals.isEmpty())
        assertEquals(0L, activity.observed_playing_ms)
    }

    @Test
    fun `same-boot untrusted interval projects after a fresh anchor`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val boot = FakeBootIdProvider(1L)
        clock.elapsed = 30_000L
        val trusted = FakeTrustedAnchorSource(clock, boot, enabled = false)
        val first = runtime(persistence, clock, trustedSource = trusted, boot = boot)
        recordPlaying(first, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        assertTrue(first.pendingUploads(10).isEmpty())

        // Process restart within the same boot: the interval coordinate is
        // older than the current elapsed clock but still belongs to this boot.
        clock.elapsed = 300_000L
        val second = runtime(persistence, clock, trustedSource = trusted, boot = boot)
        second.updateTrustedAnchor(
            TrustedPolicyClock.Anchor(
                serverTime = Instant.ofEpochMilli(clock.wall),
                elapsedRealtimeMillis = clock.elapsed,
                bootId = 1L,
            ),
        )

        val pending = second.pendingUploads(10).single()
        assertEquals(12_000L, pending.observed_playing_ms)
        assertTrue(pending.intervals.all { it.wall_trusted })
    }

    @Test
    fun `already-trusted previous-boot intervals keep their UTC timestamps`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val boot = FakeBootIdProvider(1L)
        val runtime = runtime(persistence, clock, boot = boot)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        val trustedBefore = persistence.state.activities.single().intervals.single()
        assertTrue(trustedBefore.wall_trusted)

        boot.value = 2L
        clock.elapsed = 300_000L
        runtime.updateTrustedAnchor(
            TrustedPolicyClock.Anchor(
                serverTime = Instant.ofEpochMilli(clock.wall),
                elapsedRealtimeMillis = clock.elapsed,
                bootId = 2L,
            ),
        )

        val trustedAfter = persistence.state.activities.single().intervals.single()
        assertTrue(trustedAfter.wall_trusted)
        assertEquals(trustedBefore.started_at_ms, trustedAfter.started_at_ms)
        assertEquals(trustedBefore.ended_at_ms, trustedAfter.ended_at_ms)
        assertTrue(runtime.pendingUploads(10).isNotEmpty())
    }

    @Test
    fun `untrusted retention ignores device wall clock manipulation`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val trusted = FakeTrustedAnchorSource(clock, FakeBootIdProvider(1L), enabled = false)
        val runtime = runtime(persistence, clock, trustedSource = trusted)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)

        // A student sets the clock one year forward: nothing may be deleted.
        clock.wall += 365L * 24L * 60L * 60L * 1000L
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.single().intervals.isNotEmpty())

        // And one year backward: still nothing may be deleted.
        clock.wall -= 730L * 24L * 60L * 60L * 1000L
        assertTrue(persistence.state.activities.single().intervals.isNotEmpty())

        // Monotonic age alone eventually applies retention.
        clock.elapsed = MEDIA_ACTIVITY_LOCAL_RETENTION_MS + 60_000L
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.single().intervals.isEmpty())
    }

    @Test
    fun `playback before a trusted anchor uploads only after the anchor arrives`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val trusted = FakeTrustedAnchorSource(clock, FakeBootIdProvider(1L), enabled = false)
        val runtime = runtime(persistence, clock, trustedSource = trusted)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)

        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.single().intervals.none { it.uploaded })

        runtime.updateTrustedAnchor(
            TrustedPolicyClock.Anchor(
                serverTime = Instant.ofEpochMilli(clock.wall),
                elapsedRealtimeMillis = clock.elapsed,
                bootId = 1L,
            ),
        )

        val pending = runtime.pendingUploads(10).single()
        assertEquals(12_000L, pending.observed_playing_ms)
        val interval = pending.intervals.single()
        assertTrue(interval.wall_trusted)
        assertEquals(clock.wall - 12_000L, interval.started_at_ms)
    }

    @Test
    fun `wildly incorrect wall clock never changes projected timestamps`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val trueTime = 1_750_000_000_000L
        clock.wall = 1L
        val trusted = FakeTrustedAnchorSource(clock, FakeBootIdProvider(1L), serverTimeMs = trueTime)
        val runtime = runtime(persistence, clock, trustedSource = trusted)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)

        val pending = runtime.pendingUploads(10).single()
        val interval = pending.intervals.single()
        assertTrue(interval.started_at_ms >= trueTime)
        assertEquals(trueTime, interval.started_at_ms)
        assertEquals(12_000L, interval.played_ms)
    }

    @Test
    fun `expired merge-tail intervals are pruned and cannot satisfy the threshold`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        recordPlaying(runtime, "s1", "com.spotify.music", "Usseewa", 12_000, clock)
        val activity = runtime.pendingUploads(10).single()
        runtime.markUploaded(activity.intervals.map { it.client_interval_id })

        clock.advance(MEDIA_ACTIVITY_LOCAL_RETENTION_MS + 60_000)
        runtime.checkpoint()

        val pruned = persistence.state.activities.single()
        assertEquals(activity.client_activity_id, pruned.client_activity_id)
        assertEquals(0, pruned.intervals.size)
        assertEquals(0L, pruned.observed_playing_ms)

        recordPlaying(runtime, "s2", "com.spotify.music", "Usseewa", 2_000, clock)
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertEquals(activity.client_activity_id, persistence.state.activities.single().client_activity_id)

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
        assertTrue(runtime.pendingUploads(10).isEmpty())
        assertTrue(persistence.state.activities.single().intervals.isEmpty())
    }

    @Test
    fun `continuous playback rolls into bounded intervals and stays uploadable`() = runBlocking {
        val persistence = FakePersistence()
        val clock = Clock()
        val runtime = runtime(persistence, clock)
        runtime.onSessionAdded(
            "s1",
            "com.spotify.music",
            "Spotify",
            MediaMetadataFields(title = "Long Mix"),
            playing = true,
        )
        val total = 25L * 60L * 60L * 1000L
        val segment = MEDIA_ACTIVITY_MAX_INTERVAL_SEGMENT_MS
        var remaining = total
        while (remaining > 0) {
            val step = minOf(remaining, segment)
            clock.advance(step)
            remaining -= step
            runtime.checkpoint()
        }

        // Ongoing playback is uploadable before any pause.
        val pendingWhilePlaying = runtime.pendingUploads(10).single()
        assertEquals(1, persistence.state.activities.size)
        assertTrue(pendingWhilePlaying.intervals.isNotEmpty())

        runtime.onPlaybackChanged("s1", playing = false, endReason = "stopped")

        val activity = persistence.state.activities.single()
        assertEquals(total, activity.observed_playing_ms)
        assertEquals(total, activity.intervals.sumOf { it.played_ms })
        assertTrue(activity.intervals.size >= 25)
        assertTrue(activity.intervals.all { it.played_ms <= segment })
    }

    private companion object {
        const val WALL = 1_700_000_000_000L
    }
}