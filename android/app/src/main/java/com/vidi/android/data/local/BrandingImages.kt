package com.vidi.android.data.local

import android.content.Context
import coil.imageLoader
import coil.request.ImageRequest
import com.vidi.android.data.api.TeacherBranding
import java.net.URI

/**
 * The teacher's branding images. Each one replaces artwork bundled with the
 * app; a missing or unusable URL keeps the bundled artwork.
 */
internal object BrandingImages {
    /** Only HTTPS images are shown; anything else keeps the bundled artwork. */
    fun displayableUrl(raw: String?): String? {
        val value = raw?.trim()?.takeIf { it.isNotEmpty() } ?: return null
        val uri = runCatching { URI(value) }.getOrNull() ?: return null
        return value.takeIf { uri.scheme.equals("https", ignoreCase = true) && !uri.host.isNullOrBlank() }
    }

    /** Every image a device may need to show, including the default lock image. */
    fun urls(branding: TeacherBranding): List<String> = listOfNotNull(
        branding.home_image_url,
        branding.lock_image_url,
        branding.app_block_image_url,
    ).mapNotNull(::displayableUrl).distinct()

    /**
     * Warms the shared image cache so a locked or blocked device can show the
     * teacher's images without a network connection.
     */
    fun prefetch(context: Context, branding: TeacherBranding) {
        val loader = context.imageLoader
        urls(branding).forEach { url ->
            loader.enqueue(ImageRequest.Builder(context).data(url).build())
        }
    }
}
