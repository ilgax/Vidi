package com.vidi.android.ui

import java.time.ZoneOffset
import java.time.ZonedDateTime
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class LockExpiryPolicyTest {
    private val now = ZonedDateTime.of(2026, 7, 5, 12, 0, 0, 0, ZoneOffset.UTC)

    @Test
    fun timedLockReturnsRemainingDuration() {
        assertEquals(300_000L, LockExpiryPolicy.remainingMillis("2026-07-05T12:05:00Z", now))
    }

    @Test
    fun expiredLockFinishesImmediately() {
        assertEquals(0L, LockExpiryPolicy.remainingMillis("2026-07-05T11:59:00Z", now))
    }

    @Test
    fun indefiniteLockHasNoExpiryTimer() {
        assertNull(LockExpiryPolicy.remainingMillis("indefinite", now))
    }
}
