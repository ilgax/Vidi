package com.vidi.android.worker

import com.vidi.android.data.api.MediaActivityIngestResult
import com.vidi.android.data.local.EnrollmentIdentity
import com.vidi.android.data.local.MediaActivityPersistence
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.time.Instant

class MediaArtworkRuntimeTest {
    @get:Rule val temporary = TemporaryFolder()
    private val identity = EnrollmentIdentity("token", "generation-a")
    private val image = NormalizedMediaAsset(byteArrayOf(1, 2, 3), "image/jpeg")
    private class Persistence : MediaActivityPersistence {
        var state = MediaActivityStoreState()
        override suspend fun load() = state
        override suspend fun save(state: MediaActivityStoreState) { this.state = state }
        override suspend fun clear() { state = MediaActivityStoreState() }
    }
    private class Enrollment(identity: EnrollmentIdentity) : MediaActivityEnrollmentSource {
        val value = MutableStateFlow<EnrollmentIdentity?>(identity)
        override val active = value.map { it != null }
        override suspend fun current() = value.value
    }
    private var elapsed = 0L
    private fun runtime(store: MediaAssetStore, source: Enrollment, persistence: Persistence = Persistence()) = MediaActivityRuntime(
        persistence, elapsedClock = { elapsed }, wallClock = { 1_800_000_000_000L + elapsed },
        enrollmentSource = source,
        trustedAnchorSource = StaticTrustedAnchorSource(TrustedPolicyClock.Anchor(Instant.ofEpochMilli(1_800_000_000_000L), 0L, 0L)),
        assets = store,
    )
    private suspend fun play(runtime: MediaActivityRuntime) {
        runtime.onSessionAdded("s", "app", "App", MediaMetadataFields(title = "Title"), true)
        elapsed = 12000L
        runtime.onPlaybackChanged("s", false, "paused")
    }
    private fun result(prepared: PreparedMediaActivityUpload) = MediaActivityIngestResult(
        committed_activity_ids = prepared.chunks.map { it.activity.client_activity_id },
        committed_interval_ids = prepared.chunks.flatMap { it.intervals }.map { it.client_interval_id },
    )

    @Test fun `image IO failure does not prevent successful activity upload`() = runBlocking {
        val runtime = runtime(MediaAssetStore(temporary.newFile()), Enrollment(identity))
        play(runtime)
        runtime.enrichAssets(identity, "s", "Title", image, image)
        val prepared = MediaActivityUploadSession(runtime).prepare(25, 400)!!
        assertNull(prepared.chunks.single().activity.artwork_sha256)
        runtime.acknowledge(prepared, result(prepared))
        assertFalse(runtime.hasPendingUploads())
    }

    @Test fun `committed assets remain independently eligible across runtime restart and clear on unenrollment`() = runBlocking {
        val root = temporary.newFolder()
        val source = Enrollment(identity)
        val persistence = Persistence()
        val runtime = runtime(MediaAssetStore(root), source, persistence)
        play(runtime)
        runtime.enrichAssets(identity, "s", "Title", image, image)
        assertTrue(runtime.pendingAssets(identity).isEmpty())
        val prepared = MediaActivityUploadSession(runtime).prepare(25, 400)!!
        runtime.acknowledge(prepared, result(prepared))
        assertFalse(runtime.hasPendingUploads())
        val restarted = runtime(MediaAssetStore(root), source, persistence)
        assertEquals(listOf(image.sha256), restarted.pendingAssets(identity))
        val oldEpoch = restarted.assetObservationEpoch
        source.value.value = null
        restarted.clear()
        assertTrue(restarted.assetObservationEpoch > oldEpoch)
        assertFalse(root.exists())
        source.value.value = EnrollmentIdentity("new-token", "generation-b")
        restarted.enrichAssets(identity, "s", "Title", image, image)
        restarted.acknowledge(prepared, result(prepared))
        assertTrue(restarted.pendingAssets(source.current()!!).isEmpty())
        assertNull(restarted.readAsset(source.current()!!, image.sha256))
        // Even a callback queued before clear but processed under the new
        // identity cannot persist its old observation.
        restarted.enrichAssets(source.current()!!, "s", "Title", image, image, oldEpoch)
        assertNull(restarted.readAsset(source.current()!!, image.sha256))
    }

    @Test fun `old acknowledgement cannot swallow newer artwork enrichment`() = runBlocking {
        val runtime = runtime(MediaAssetStore(temporary.newFolder()), Enrollment(identity))
        play(runtime)
        val original = MediaActivityUploadSession(runtime).prepare(25, 400)!!
        runtime.enrichAssets(identity, "s", "Title", image, image)
        runtime.acknowledge(original, result(original))
        assertTrue(runtime.hasPendingUploads())
        assertTrue(runtime.pendingAssets(identity).isEmpty())
        val enriched = MediaActivityUploadSession(runtime).prepare(25, 400)!!
        runtime.acknowledge(enriched, result(enriched))
        assertEquals(listOf(image.sha256), runtime.pendingAssets(identity))
    }

    @Test fun `failed image requests never gate committed telemetry and retry independently`() = runBlocking {
        val runtime = runtime(MediaAssetStore(temporary.newFolder()), Enrollment(identity))
        play(runtime)
        runtime.enrichAssets(identity, "s", "Title", image, image)
        var sends = 0
        val uploader = MediaAssetUploadSession(runtime) { captured, hash, bytes ->
            assertEquals(identity, captured)
            assertEquals(image.sha256, hash)
            assertArrayEquals(image.bytes, bytes.bytes)
            sends++
            throw java.io.IOException("offline")
        }
        // Ordinary telemetry always goes first. Waiting is not a retry: the
        // activity worker enqueues image work again after its batch.
        assertFalse(uploader.upload())
        assertEquals(0, sends)
        val prepared = MediaActivityUploadSession(runtime).prepare(25, 400)!!
        runtime.acknowledge(prepared, result(prepared))
        assertTrue(uploader.upload())
        assertEquals(1, sends)
        assertFalse(runtime.hasPendingUploads())
        assertEquals(listOf(image.sha256), runtime.pendingAssets(identity))
        assertTrue(MediaAssetUploadSession(runtime) { _, _, _ -> 425 }.upload())
        assertEquals(listOf(image.sha256), runtime.pendingAssets(identity))
        assertFalse(MediaAssetUploadSession(runtime) { _, _, _ -> 204 }.upload())
        assertTrue(runtime.pendingAssets(identity).isEmpty())
        assertNull(runtime.readAsset(identity, image.sha256))
    }

    @Test fun `permanent image failures drop only image bytes`() = runBlocking {
        for (status in listOf(201, 400, 413, 415, 422, 409)) {
            elapsed = 0L
            val runtime = runtime(MediaAssetStore(temporary.newFolder()), Enrollment(identity))
            play(runtime)
            runtime.enrichAssets(identity, "s", "Title", image, image)
            val prepared = MediaActivityUploadSession(runtime).prepare(25, 400)!!
            runtime.acknowledge(prepared, result(prepared))
            assertFalse(MediaAssetUploadSession(runtime) { _, _, _ -> status }.upload())
            assertTrue(runtime.pendingAssets(identity).isEmpty())
            assertNull(runtime.readAsset(identity, image.sha256))
            assertFalse(runtime.hasPendingUploads())
        }
    }

}
