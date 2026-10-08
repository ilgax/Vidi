package com.vidi.android.worker

import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Color
import android.media.MediaMetadata
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf
import android.graphics.drawable.BitmapDrawable
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import java.io.File

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [33], manifest = Config.NONE)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class MediaArtworkProcessorTest {
    private val context get() = RuntimeEnvironment.getApplication()
    private fun bitmap(color: Int, width: Int = 320, height: Int = 180) =
        Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888).apply { eraseColor(color) }

    @Test fun `bitmap preference precedes all URI metadata and tries usable candidates`() {
        val processor = MediaArtworkProcessor(context)
        val display = bitmap(Color.RED)
        val art = bitmap(Color.BLUE)
        val album = bitmap(Color.GREEN)
        val metadata = MediaMetadata.Builder()
            .putBitmap(MediaMetadata.METADATA_KEY_DISPLAY_ICON, display)
            .putBitmap(MediaMetadata.METADATA_KEY_ART, art)
            .putBitmap(MediaMetadata.METADATA_KEY_ALBUM_ART, album)
            .putString(MediaMetadata.METADATA_KEY_DISPLAY_ICON_URI, "https://must-never-fetch.invalid/image")
            .build()
        assertEquals(MediaArtworkProcessor.normalize(display, MediaArtworkProcessor.ARTWORK_MAX_SIDE)!!.sha256, processor.artwork(metadata)!!.sha256)
        val withoutDisplay = MediaMetadata.Builder()
            .putBitmap(MediaMetadata.METADATA_KEY_DISPLAY_ICON, bitmap(Color.TRANSPARENT))
            .putBitmap(MediaMetadata.METADATA_KEY_ART, art)
            .putBitmap(MediaMetadata.METADATA_KEY_ALBUM_ART, album).build()
        assertEquals(MediaArtworkProcessor.normalize(art, MediaArtworkProcessor.ARTWORK_MAX_SIDE)!!.sha256, processor.artwork(withoutDisplay)!!.sha256)
        assertEquals(MediaArtworkProcessor.normalize(album, MediaArtworkProcessor.ARTWORK_MAX_SIDE)!!.sha256, processor.artwork(
            MediaMetadata.Builder().putBitmap(MediaMetadata.METADATA_KEY_ALBUM_ART, album).build())!!.sha256)
    }

    @Test fun `normalization preserves ratio and small dimensions emits bounded stable JPEG or alpha PNG`() {
        for ((color, mime) in listOf(Color.RED to "image/jpeg", 0x4488aaee to "image/png")) {
            for ((width, height) in listOf(640 to 360, 360 to 640, 12 to 8)) {
                val source = bitmap(color, width, height)
                val asset = MediaArtworkProcessor.normalize(source)!!
                val decoded = BitmapFactory.decodeByteArray(asset.bytes, 0, asset.bytes.size)
                val expected = MediaArtworkProcessor.dimensions(width, height)
                assertEquals(expected.first, decoded.width)
                assertEquals(expected.second, decoded.height)
                assertTrue(decoded.width <= 160 && decoded.height <= 160)
                assertTrue(asset.bytes.size <= 256 * 1024)
                assertEquals(mime, asset.mime)
                assertTrue(asset.sha256.matches(Regex("[0-9a-f]{64}")))
                assertEquals(asset.sha256, MediaArtworkProcessor.normalize(source)!!.sha256)
            }
        }
    }

    @Test fun `artwork keeps a YouTube sized thumbnail while icons stay small`() {
        val source = bitmap(Color.RED, 1280, 720)
        val artwork = MediaArtworkProcessor.normalize(source, MediaArtworkProcessor.ARTWORK_MAX_SIDE)!!
        val decoded = BitmapFactory.decodeByteArray(artwork.bytes, 0, artwork.bytes.size)
        assertEquals(480, decoded.width)
        assertEquals(270, decoded.height)
        assertTrue(artwork.bytes.size <= 256 * 1024)
        val icon = MediaArtworkProcessor.normalize(source)!!
        assertEquals(160, BitmapFactory.decodeByteArray(icon.bytes, 0, icon.bytes.size).width)
    }

    @Test fun `HTTP HTTPS and unknown schemes never reach resolver`() {
        val processor = MediaArtworkProcessor(context)
        for (scheme in listOf("http", "https", "ftp", "data", "HTTP")) {
            assertFalse(MediaArtworkProcessor.localScheme(scheme))
            val metadata = MediaMetadata.Builder()
                .putString(MediaMetadata.METADATA_KEY_DISPLAY_ICON_URI, "$scheme://127.0.0.1:1/image")
                .putString(MediaMetadata.METADATA_KEY_ART_URI, "$scheme://127.0.0.1:1/image")
                .putString(MediaMetadata.METADATA_KEY_ALBUM_ART_URI, "$scheme://127.0.0.1:1/image").build()
            assertNull(processor.artwork(metadata))
        }
    }

    @Test fun `local URI fallback obeys order and rejects pathological dimensions`() {
        val first = File(context.cacheDir, "first.png")
        val second = File(context.cacheDir, "second.png")
        val pathological = File(context.cacheDir, "huge.png")
        val red = bitmap(Color.RED)
        val blue = bitmap(Color.BLUE)
        first.outputStream().use { red.compress(Bitmap.CompressFormat.PNG, 100, it) }
        second.outputStream().use { blue.compress(Bitmap.CompressFormat.PNG, 100, it) }
        bitmap(Color.RED, 9000, 1).let { image -> pathological.outputStream().use { image.compress(Bitmap.CompressFormat.PNG, 100, it) } }
        fun metadata(display: File) = MediaMetadata.Builder()
            .putString(MediaMetadata.METADATA_KEY_DISPLAY_ICON_URI, display.toURI().toString())
            .putString(MediaMetadata.METADATA_KEY_ART_URI, second.toURI().toString()).build()
        val processor = MediaArtworkProcessor(context)
        val asset = processor.artwork(metadata(first))!!
        assertEquals("image/jpeg", asset.mime)
        val rejected = processor.artwork(metadata(pathological))!!
        assertNotEquals(asset.sha256, rejected.sha256)
        assertFalse(MediaArtworkProcessor.reasonableBounds(Int.MAX_VALUE, Int.MAX_VALUE))
        assertFalse(MediaArtworkProcessor.reasonableBounds(8192, 8192))
        assertNull(processor.artwork(MediaMetadata.Builder().putString(MediaMetadata.METADATA_KEY_ART_URI, pathological.toURI().toString()).build()))
    }

    @Test fun `application icon supplies independent fallback and missing packages are silent`() {
        shadowOf(context.packageManager).setApplicationIcon(context.packageName, BitmapDrawable(context.resources, bitmap(Color.RED)))
        val processor = MediaArtworkProcessor(context)
        assertNull(processor.artwork(null))
        assertNotNull(processor.appIcon(context.packageName))
        assertSame(processor.appIcon(context.packageName), processor.appIcon(context.packageName))
        assertNull(processor.appIcon("missing.package"))
    }
}
