package com.vidi.android.worker

import com.vidi.android.data.local.DeviceStore

/**
 * Authenticated Vidi server-time anchor. Media Activity projects its monotonic
 * interval coordinates onto this anchor, so the user-controlled device wall
 * clock never affects duration, ordering or overlap.
 */
internal interface MediaTrustedAnchorSource {
    suspend fun current(): TrustedPolicyClock.Anchor?
}

internal class DeviceStoreTrustedAnchorSource(
    private val deviceStore: DeviceStore,
) : MediaTrustedAnchorSource {
    override suspend fun current(): TrustedPolicyClock.Anchor? = deviceStore.trustedTimeAnchor()
}

internal object TrustedMediaProjection {
    /**
     * Projects a monotonic elapsed coordinate onto the trusted UTC anchor.
     * Coordinates before the anchor are projected backwards consistently; the
     * runtime only offers coordinates that belong to the anchor's boot.
     */
    fun project(anchor: TrustedPolicyClock.Anchor, elapsedMs: Long): Long =
        anchor.serverTime.toEpochMilli() + (elapsedMs - anchor.elapsedRealtimeMillis)
}