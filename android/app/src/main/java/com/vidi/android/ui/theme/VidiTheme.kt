package com.vidi.android.ui.theme

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.LinearOutSlowInEasing
import androidx.compose.animation.core.MutableTransitionState
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.animation.fadeIn
import androidx.compose.animation.slideInVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Shapes
import androidx.compose.material3.Surface
import androidx.compose.material3.Typography
import androidx.compose.material3.darkColorScheme
import androidx.compose.material3.lightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.runtime.staticCompositionLocalOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.scale
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.Font
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.vidi.android.R

/**
 * Vidi palette shared with the teacher dashboard: warm paper neutrals, an
 * evergreen accent and earthy status tones.
 */
@Immutable
data class VidiPalette(
    val canvas: Color,
    val surface: Color,
    val surfaceSubtle: Color,
    val ink: Color,
    val muted: Color,
    val line: Color,
    val accent: Color,
    val accentSoft: Color,
    val onAccent: Color,
    val success: Color,
    val successSoft: Color,
    val attention: Color,
    val attentionSoft: Color,
    val danger: Color,
    val dangerSoft: Color,
)

internal val LightPalette = VidiPalette(
    canvas = Color(0xFFF5F1EA),
    surface = Color(0xFFFFFDF9),
    surfaceSubtle = Color(0xFFF3EEE6),
    ink = Color(0xFF24211D),
    muted = Color(0xFF736A5E),
    line = Color(0xFFE7E0D4),
    accent = Color(0xFF30634A),
    accentSoft = Color(0xFFE4EEE7),
    onAccent = Color(0xFFFFFDF9),
    success = Color(0xFF4A8058),
    successSoft = Color(0xFFE6EFE8),
    attention = Color(0xFFB98733),
    attentionSoft = Color(0xFFF7EDD6),
    danger = Color(0xFFB05446),
    dangerSoft = Color(0xFFF7E4E0),
)

internal val DarkPalette = VidiPalette(
    canvas = Color(0xFF171512),
    surface = Color(0xFF221F1B),
    surfaceSubtle = Color(0xFF2B2722),
    ink = Color(0xFFF1EBE1),
    muted = Color(0xFFA99F91),
    line = Color(0xFF36312A),
    accent = Color(0xFF93C3A7),
    accentSoft = Color(0xFF24342B),
    onAccent = Color(0xFF16211B),
    success = Color(0xFF90B89A),
    successSoft = Color(0xFF223027),
    attention = Color(0xFFDFBD72),
    attentionSoft = Color(0xFF3A2F1C),
    danger = Color(0xFFD99488),
    dangerSoft = Color(0xFF3A221F),
)

val LocalVidiPalette = staticCompositionLocalOf { LightPalette }

val VidiSerif = FontFamily(
    Font(R.font.fraunces_regular, FontWeight.Normal),
    Font(R.font.fraunces_semibold, FontWeight.SemiBold),
)

private fun serif(size: Int, line: Int, weight: FontWeight = FontWeight.Normal, tracking: Double = -0.2) =
    TextStyle(fontFamily = VidiSerif, fontWeight = weight, fontSize = size.sp, lineHeight = line.sp, letterSpacing = tracking.sp)

private fun sans(size: Int, line: Int, weight: FontWeight = FontWeight.Normal) =
    TextStyle(fontFamily = FontFamily.SansSerif, fontWeight = weight, fontSize = size.sp, lineHeight = line.sp)

internal val VidiTypography = Typography(
    displayLarge = serif(48, 54, tracking = -1.0),
    displayMedium = serif(40, 46, tracking = -0.8),
    displaySmall = serif(34, 40, tracking = -0.6),
    headlineLarge = serif(32, 38, tracking = -0.5),
    headlineMedium = serif(28, 34, tracking = -0.4),
    headlineSmall = serif(24, 30, tracking = -0.3),
    titleLarge = serif(22, 28),
    titleMedium = sans(17, 24, FontWeight.Medium),
    titleSmall = sans(15, 22, FontWeight.Medium),
    bodyLarge = sans(17, 26),
    bodyMedium = sans(16, 24),
    bodySmall = sans(14, 20),
    labelLarge = sans(16, 22, FontWeight.Medium),
    labelMedium = sans(14, 20, FontWeight.Medium),
    labelSmall = sans(13, 18, FontWeight.Medium),
)

internal val VidiShapes = Shapes(
    extraSmall = RoundedCornerShape(10.dp),
    small = RoundedCornerShape(14.dp),
    medium = RoundedCornerShape(20.dp),
    large = RoundedCornerShape(26.dp),
    extraLarge = RoundedCornerShape(32.dp),
)

@Composable
fun VidiTheme(darkTheme: Boolean = isSystemInDarkTheme(), content: @Composable () -> Unit) {
    val p = if (darkTheme) DarkPalette else LightPalette
    val scheme = if (darkTheme) {
        darkColorScheme(
            primary = p.accent, onPrimary = p.onAccent, primaryContainer = p.accentSoft, onPrimaryContainer = p.ink,
            secondary = p.attention, onSecondary = p.canvas, secondaryContainer = p.attentionSoft, onSecondaryContainer = p.ink,
            background = p.canvas, onBackground = p.ink, surface = p.surface, onSurface = p.ink,
            surfaceVariant = p.surfaceSubtle, onSurfaceVariant = p.muted, surfaceTint = Color.Transparent,
            outline = Color(0xFF4A443B), outlineVariant = p.line,
            error = p.danger, onError = p.canvas, errorContainer = p.dangerSoft, onErrorContainer = p.ink,
        )
    } else {
        lightColorScheme(
            primary = p.accent, onPrimary = p.onAccent, primaryContainer = p.accentSoft, onPrimaryContainer = Color(0xFF1C352A),
            secondary = p.attention, onSecondary = p.surface, secondaryContainer = p.attentionSoft, onSecondaryContainer = Color(0xFF4A3419),
            background = p.canvas, onBackground = p.ink, surface = p.surface, onSurface = p.ink,
            surfaceVariant = p.surfaceSubtle, onSurfaceVariant = p.muted, surfaceTint = Color.Transparent,
            outline = Color(0xFFD4CBBC), outlineVariant = p.line,
            error = p.danger, onError = p.surface, errorContainer = p.dangerSoft, onErrorContainer = Color(0xFF5F2A25),
        )
    }
    CompositionLocalProvider(LocalVidiPalette provides p) {
        MaterialTheme(colorScheme = scheme, typography = VidiTypography, shapes = VidiShapes, content = content)
    }
}

/** A soft paper card with a hairline border. */
@Composable
fun VidiCard(modifier: Modifier = Modifier, content: @Composable () -> Unit) {
    val p = LocalVidiPalette.current
    Surface(
        modifier = modifier,
        shape = MaterialTheme.shapes.large,
        color = p.surface,
        border = BorderStroke(1.dp, p.line),
        shadowElevation = 1.dp,
        content = content,
    )
}

/** The Vidi eye mark drawn in code so it scales crisply everywhere. */
@Composable
fun VidiMark(size: Dp = 40.dp, background: Color = LocalVidiPalette.current.accent, foreground: Color = LocalVidiPalette.current.onAccent) {
    Canvas(Modifier.size(size)) {
        drawCircle(background)
        val w = this.size.width
        val h = this.size.height
        val eye = Path().apply {
            moveTo(w * 0.19f, h * 0.5f)
            quadraticBezierTo(w * 0.5f, h * 0.12f, w * 0.81f, h * 0.5f)
            quadraticBezierTo(w * 0.5f, h * 0.88f, w * 0.19f, h * 0.5f)
            close()
        }
        drawPath(eye, foreground, style = Stroke(width = w * 0.055f, join = StrokeJoin.Round))
        // Cream pupil vanishes on the pale dark-theme accent; keep it dark there.
        val pupil = if (background.luminance() > 0.3f) foreground else Color(0xFFE9DCC2)
        drawCircle(pupil, radius = w * 0.1f, center = Offset(w / 2, h / 2))
    }
}

/** A status dot that breathes gently while [pulse] is true. */
@Composable
fun StatusDot(color: Color, pulse: Boolean, size: Dp = 12.dp) {
    val transition = rememberInfiniteTransition(label = "status-dot")
    val halo by transition.animateFloat(
        initialValue = 1f,
        targetValue = if (pulse) 2.2f else 1f,
        animationSpec = infiniteRepeatable(tween(1600, easing = FastOutSlowInEasing), RepeatMode.Restart),
        label = "halo",
    )
    val haloAlpha by transition.animateFloat(
        initialValue = if (pulse) 0.35f else 0f,
        targetValue = 0f,
        animationSpec = infiniteRepeatable(tween(1600, easing = FastOutSlowInEasing), RepeatMode.Restart),
        label = "halo-alpha",
    )
    Box(Modifier.size(size * 2.4f), contentAlignment = Alignment.Center) {
        Box(Modifier.size(size).scale(halo).background(color.copy(alpha = haloAlpha), CircleShape))
        Box(Modifier.size(size).background(color, CircleShape))
    }
}

/** Fades and lifts its content in once, staggered by [delayMillis]. */
@Composable
fun Reveal(delayMillis: Int = 0, content: @Composable () -> Unit) {
    val state = remember { MutableTransitionState(false).apply { targetState = true } }
    AnimatedVisibility(
        visibleState = state,
        enter = fadeIn(tween(500, delayMillis, LinearOutSlowInEasing)) +
            slideInVertically(tween(600, delayMillis, FastOutSlowInEasing)) { it / 6 },
    ) { content() }
}
