package com.vidi.android.worker

import java.time.Instant

/**
 * Trusted policy clock anchored to an authenticated Vidi Core heartbeat.
 *
 * [availableWhen] is a best-effort monotonic source: it returns a value only
 * when the caller can currently measure elapsed monotonic time, so a delta can
 * be applied to the trusted anchor. The current device wall clock never
 * participates in advancing [TrustedPolicyTime.Available].
 */
internal class TrustedPolicyClock(
    private val elapsedMillis: () -> Long = { android.os.SystemClock.elapsedRealtime() },
) {
    internal data class Anchor(
        val serverTime: Instant,
        val elapsedRealtimeMillis: Long,
        // Boot that produced this anchor. An anchor from a previous boot is
        // never valid merely because the current elapsed clock later exceeds
        // its old value.
        val bootId: Long = 0L,
    )

    internal val hasAnchor: Boolean
        get() = anchor != null

    @Volatile
    private var anchor: Anchor? = null

    fun reload(anchor: Anchor?) {
        this.anchor = anchor
    }

    fun clear() {
        this.anchor = null
    }

    /**
     * Returns current trusted time when a valid anchor exists and monotonic
     * time is currently measurable.
     */
    fun currentNow(): TrustedPolicyTime {
        val currentAnchor = anchor ?: return TrustedPolicyTime.Unavailable("no anchor")
        val nowElapsed = runCatching { elapsedMillis() }.getOrNull()
            ?: return TrustedPolicyTime.Unavailable("monotonic clock unavailable")
        if (nowElapsed < currentAnchor.elapsedRealtimeMillis) {
            // The device rebooted: elapsedRealtime restarted, so the persisted
            // anchor cannot be advanced. Do not re-derive it from the device
            // wall clock; a fresh authenticated heartbeat is required.
            return TrustedPolicyTime.Unavailable("anchor predates boot")
        }
        return TrustedPolicyTime.Available(
            currentAnchor.serverTime.plusMillis(nowElapsed - currentAnchor.elapsedRealtimeMillis),
        )
    }

    /** Re-anchors to [serverTime] captured at [nowElapsed]. */
    fun reanchor(serverTime: Instant, nowElapsed: Long) {
        this.anchor = Anchor(serverTime, nowElapsed)
    }
}

internal sealed class TrustedPolicyTime {
    abstract val isAvailable: Boolean

    data class Available(val instant: Instant) : TrustedPolicyTime() {
        override val isAvailable: Boolean = true
    }

    data class Unavailable(val reason: String) : TrustedPolicyTime() {
        override val isAvailable: Boolean = false
    }

    fun asInstantOrNull(): Instant? = (this as? Available)?.instant
}
