package com.vidi.android.worker

/**
 * Provider-agnostic metadata normalization for Android MediaSession metadata.
 *
 * Title/subtitle/creator/duration and normalized artwork hashes are retained.
 * Artwork is processed separately by MediaArtworkProcessor; album names and
 * source URIs are never persisted or uploaded.
 */
object MediaMetadataPolicy {
    fun normalizeText(
        raw: String?,
        maxCodePoints: Int = MEDIA_ACTIVITY_MAX_TEXT_CODE_POINTS,
    ): String? {
        val trimmed = raw?.trim().orEmpty()
        if (trimmed.isEmpty()) return null
        return takeCodePoints(trimmed, maxCodePoints)
    }

    /** Bounds a string without splitting surrogate pairs or combining marks. */
    fun takeCodePoints(value: String, maxCodePoints: Int): String {
        if (maxCodePoints <= 0) return ""
        if (value.codePointCount(0, value.length) <= maxCodePoints) return value
        return value.substring(0, value.offsetByCodePoints(0, maxCodePoints))
    }

    /** Deterministic end reason for any non-PLAYING PlaybackState. */
    fun endReasonFor(stateCode: Int?): String = when (stateCode) {
        null, 0 -> "none" // PlaybackState.STATE_NONE
        1 -> "stopped" // STATE_STOPPED
        2 -> "paused" // STATE_PAUSED
        6 -> "buffering" // STATE_BUFFERING
        7 -> "error" // STATE_ERROR
        8 -> "connecting" // STATE_CONNECTING
        4, 5, 9, 10, 11 -> "seeking" // FAST_FORWARDING/REWINDING/SKIPPING_*
        else -> "unknown"
    }
}