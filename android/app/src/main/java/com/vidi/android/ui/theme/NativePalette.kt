package com.vidi.android.ui.theme

import android.content.Context
import android.content.res.Configuration
import android.graphics.Typeface
import androidx.compose.ui.graphics.toArgb
import androidx.core.content.res.ResourcesCompat
import com.vidi.android.R

/** The Compose palette as ARGB ints for overlays built from platform views. */
internal class NativePalette(context: Context) {
    private val p = if (
        context.resources.configuration.uiMode and Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
    ) DarkPalette else LightPalette

    val canvas = p.canvas.toArgb()
    val surface = p.surface.toArgb()
    val surfaceSubtle = p.surfaceSubtle.toArgb()
    val ink = p.ink.toArgb()
    val muted = p.muted.toArgb()
    val line = p.line.toArgb()
    val accent = p.accent.toArgb()
    val accentSoft = p.accentSoft.toArgb()
    val onAccent = p.onAccent.toArgb()
    val attention = p.attention.toArgb()

    /** Fraunces for headings; falls back to the platform serif if unavailable. */
    val serif: Typeface = runCatching { ResourcesCompat.getFont(context, R.font.fraunces_regular) }.getOrNull()
        ?: Typeface.SERIF
}
