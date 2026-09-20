package com.vidi.android.worker

import android.content.Context
import android.provider.Settings

/**
 * Stable identity of the current Android boot. Monotonic elapsedRealtime
 * coordinates and persisted trusted anchors are only valid within the boot
 * that produced them, regardless of numeric elapsed values.
 */
internal fun interface BootIdProvider {
    fun current(): Long
}

internal class SystemBootIdProvider(private val context: Context) : BootIdProvider {
    override fun current(): Long = runCatching {
        Settings.Global.getInt(context.contentResolver, Settings.Global.BOOT_COUNT, 0).toLong()
    }.getOrDefault(0L)
}