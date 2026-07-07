package com.vidi.android.ui

import java.time.Duration
import java.time.ZonedDateTime

internal object LockExpiryPolicy {
    fun remainingMillis(until: String?, now: ZonedDateTime = ZonedDateTime.now()): Long? {
        if (until.isNullOrBlank() || until == "none" || until == "indefinite") return null
        val expiry = runCatching { ZonedDateTime.parse(until) }.getOrNull() ?: return null
        return Duration.between(now, expiry).toMillis().coerceAtLeast(0)
    }
}
