package com.vidi.android.worker

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.media.MediaMetadata
import android.net.Uri
import java.io.ByteArrayOutputStream

/** Runs only on the dedicated artwork dispatcher; never on a playback callback. */
internal class MediaArtworkProcessor(private val context: Context) {
    fun artwork(metadata: MediaMetadata?): NormalizedMediaAsset? {
        if (metadata == null) return null
        for (key in BITMAP_KEYS) {
            safely { metadata.getBitmap(key)?.let { normalize(it, ARTWORK_MAX_SIDE) } }?.let { return it }
        }
        for (key in URI_KEYS) {
            safely {
                val raw = metadata.getString(key) ?: return@safely null
                val uri = Uri.parse(raw)
                if (!localScheme(uri.scheme)) return@safely null
                decodeLocal(uri)
            }?.let { return it }
        }
        return null
    }

    fun appIcon(packageName: String): NormalizedMediaAsset? = synchronized(iconCache) {
        if (iconCache.containsKey(packageName)) return@synchronized iconCache[packageName]
        val result = safely {
            val drawable = context.packageManager.getApplicationIcon(packageName)
            val (width, height) = dimensions(drawable.intrinsicWidth.coerceAtLeast(1), drawable.intrinsicHeight.coerceAtLeast(1))
            val bitmap = Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888)
            try {
                drawable.setBounds(0, 0, width, height)
                drawable.draw(Canvas(bitmap))
                normalize(bitmap)
            } finally { bitmap.recycle() }
        }
        iconCache[packageName] = result
        result
    }

    private fun decodeLocal(uri: Uri): NormalizedMediaAsset? {
        val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
        context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
        if (!reasonableBounds(bounds.outWidth, bounds.outHeight)) return null
        val options = BitmapFactory.Options().apply {
            inSampleSize = 1
            while (maxOf(bounds.outWidth, bounds.outHeight) / inSampleSize > ARTWORK_MAX_SIDE * 2) inSampleSize *= 2
        }
        val bitmap = context.contentResolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, options) } ?: return null
        return try { normalize(bitmap, ARTWORK_MAX_SIDE) } finally { bitmap.recycle() }
    }

    companion object {
        val BITMAP_KEYS = listOf(MediaMetadata.METADATA_KEY_DISPLAY_ICON, MediaMetadata.METADATA_KEY_ART, MediaMetadata.METADATA_KEY_ALBUM_ART)
        val URI_KEYS = listOf(MediaMetadata.METADATA_KEY_DISPLAY_ICON_URI, MediaMetadata.METADATA_KEY_ART_URI, MediaMetadata.METADATA_KEY_ALBUM_ART_URI)
        private val iconCache = mutableMapOf<String, NormalizedMediaAsset?>()
        fun localScheme(scheme: String?) = scheme in setOf("content", "android.resource", "file")
        fun reasonableBounds(width: Int, height: Int) = width in 1..8192 && height in 1..8192 && width.toLong() * height <= 16_777_216
        // Icons stay small; artwork is large enough to show like a YouTube
        // thumbnail on the dev dashboard (480x270 for 16:9).
        const val ICON_MAX_SIDE = 160
        const val ARTWORK_MAX_SIDE = 480
        fun dimensions(width: Int, height: Int, maxSide: Int = ICON_MAX_SIDE): Pair<Int, Int> {
            val scale = minOf(1.0, maxSide.toDouble() / width, maxSide.toDouble() / height)
            return maxOf(1, (width * scale).toInt()) to maxOf(1, (height * scale).toInt())
        }
        private fun <T> safely(block: () -> T?): T? = try { block() } catch (_: Exception) { null } catch (_: OutOfMemoryError) { null }

        fun normalize(source: Bitmap, maxSide: Int = ICON_MAX_SIDE): NormalizedMediaAsset? = safely {
            if (source.isRecycled || source.width < 1 || source.height < 1) return@safely null
            val (width, height) = dimensions(source.width, source.height, maxSide)
            // Scale before making a software copy, including hardware bitmaps;
            // the copy used for pixel inspection is always at most maxSide square.
            val scaled = Bitmap.createScaledBitmap(source, width, height, true)
            var bitmap = try {
                scaled.copy(Bitmap.Config.ARGB_8888, false) ?: return@safely null
            } finally {
                if (scaled !== source) scaled.recycle()
            }
            try {
                val pixels = IntArray(width * height)
                bitmap.getPixels(pixels, 0, width, 0, 0, width, height)
                if (pixels.all { (it ushr 24) == 0 }) return@safely null
                val alpha = pixels.any { (it ushr 24) < 255 }
                val format = if (alpha) Bitmap.CompressFormat.PNG else Bitmap.CompressFormat.JPEG
                val mime = if (alpha) "image/png" else "image/jpeg"
                while (true) {
                    for (quality in listOf(88, 70, 50)) {
                        val bytes = ByteArrayOutputStream().use { output ->
                            if (!bitmap.compress(format, quality, output)) return@safely null
                            output.toByteArray()
                        }
                        if (bytes.isNotEmpty() && bytes.size <= MEDIA_ASSET_MAX_BYTES) return@safely NormalizedMediaAsset(bytes, mime)
                        if (alpha) break
                    }
                    if (bitmap.width == 1 && bitmap.height == 1) return@safely null
                    val smaller = Bitmap.createScaledBitmap(bitmap, maxOf(1, bitmap.width / 2), maxOf(1, bitmap.height / 2), true)
                    bitmap.recycle()
                    bitmap = smaller
                }
                @Suppress("UNREACHABLE_CODE") null
            } finally { bitmap.recycle() }
        }
    }
}
