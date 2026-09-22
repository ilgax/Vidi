package com.vidi.android.worker

import org.junit.Assert.*
import org.junit.Test

class MediaArtworkStateTest {
    private val artwork = "a".repeat(64)
    private val newer = "b".repeat(64)
    private val icon = "c".repeat(64)

    @Test fun `late and changing artwork enrich without splitting or changing played time`() {
        val machine = MediaActivityStateMachine()
        machine.onSessionAdded("session", "youtube", "YouTube", MediaMetadataFields(title = "Video"), true, 0, 100_000)
        val id = machine.snapshot().activities.single().client_activity_id
        machine.onMetadataChanged("session", MediaMetadataFields(title = "Video", artworkSha256 = artwork, appIconSha256 = icon), 3000, 103_000)
        machine.onMetadataChanged("session", MediaMetadataFields(title = "Video", artworkSha256 = newer), 6000, 106_000)
        machine.onMetadataChanged("session", MediaMetadataFields(title = "Video", artworkSha256 = ""), 9000, 109_000)
        machine.onPlaybackChanged("session", false, "paused", 12000, 112_000)
        val activity = machine.snapshot().activities.single()
        assertEquals(id, activity.client_activity_id)
        assertEquals(newer, activity.artwork_sha256)
        assertEquals(icon, activity.app_icon_sha256)
        assertEquals(12000L, activity.observed_playing_ms)
        assertEquals(1, activity.intervals.size)
        assertEquals(1, machine.pendingUploads(10).size)
    }

    @Test fun `image appearing after acknowledged pause queues idempotent enrichment`() {
        val machine = MediaActivityStateMachine()
        machine.onSessionAdded("s", "app", "App", MediaMetadataFields(title = "Title"), true, 0, 100_000)
        machine.onPlaybackChanged("s", false, "paused", 12000, 112_000)
        val interval = machine.snapshot().activities.single().intervals.single().client_interval_id
        machine.markUploaded(listOf(interval))
        assertFalse(machine.hasPendingUploads())
        machine.enrichAssets("s", "Title", artwork, icon)
        val pending = machine.pendingUploads(10).single()
        assertEquals(interval, pending.intervals.single().client_interval_id)
        assertEquals(12000L, pending.observed_playing_ms)
        assertEquals(artwork, pending.artwork_sha256)
        machine.enrichAssets("s", "Title", null, null)
        assertEquals(artwork, machine.snapshot().activities.single().artwork_sha256)
    }

    @Test fun `old title artwork cannot enrich the next title`() {
        val machine = MediaActivityStateMachine()
        machine.onSessionAdded("s", "app", "App", MediaMetadataFields(title = "A", artworkSha256 = artwork), true, 0, 100_000)
        machine.onMetadataChanged("s", MediaMetadataFields(title = "B"), 12000, 112_000)
        machine.enrichAssets("s", "A", artwork, icon)
        val latest = machine.snapshot().activities.last()
        assertEquals("B", latest.title)
        assertNull(latest.artwork_sha256)
    }
}
