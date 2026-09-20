package com.vidi.android.worker

import kotlinx.serialization.Serializable

@Serializable
data class MediaTimebaseState(
    val anchor_wall_ms: Long,
    val anchor_elapsed_ms: Long,
    val last_projected_ms: Long,
)

/**
 * Stable monotonic-to-wall projection for Media Activity timestamps.
 *
 * elapsedRealtime is authoritative. The projection advances with elapsed time
 * and follows wall-clock corrections only in the forward direction, so the
 * projected offset is non-decreasing and the mapping is strictly increasing
 * with slope at least 1:
 *
 * - sequential playback intervals can never become falsely overlapping,
 * - genuinely concurrent sessions keep their exact overlap,
 * - wall corrections can neither stretch nor shrink aggregate Media Time.
 *
 * A backward correction leaves the projection on the previous timeline until
 * the wall clock catches up, which is conservative and never fabricates time.
 * An elapsedRealtime reset (reboot) re-anchors safely without moving before the
 * last projected instant.
 */
internal class MediaTimebase(initial: MediaTimebaseState? = null) {
    private var anchorWallMs = initial?.anchor_wall_ms ?: 0L
    private var anchorElapsedMs = initial?.anchor_elapsed_ms ?: 0L
    private var lastProjectedMs = initial?.last_projected_ms ?: Long.MIN_VALUE
    private var initialized = initial != null

    fun project(nowElapsedMs: Long, nowWallMs: Long): Long {
        if (!initialized || nowElapsedMs < anchorElapsedMs) {
            // First use or elapsedRealtime reset after reboot.
            initialized = true
            anchorElapsedMs = nowElapsedMs
            anchorWallMs = maxOf(nowWallMs, lastProjectedMs)
        } else {
            val candidateOffset = nowWallMs - nowElapsedMs
            val currentOffset = anchorWallMs - anchorElapsedMs
            if (candidateOffset > currentOffset) {
                // Forward wall-clock correction: follow it.
                anchorWallMs = nowWallMs
                anchorElapsedMs = nowElapsedMs
            }
        }
        val projected = anchorWallMs + (nowElapsedMs - anchorElapsedMs)
        val monotonic = maxOf(projected, lastProjectedMs)
        lastProjectedMs = monotonic
        return monotonic
    }

    fun state(): MediaTimebaseState? =
        if (initialized) {
            MediaTimebaseState(anchorWallMs, anchorElapsedMs, lastProjectedMs)
        } else {
            null
        }
}