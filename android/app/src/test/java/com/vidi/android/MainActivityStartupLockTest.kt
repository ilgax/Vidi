package com.vidi.android

import com.vidi.android.data.local.StoredLockState
import java.time.ZonedDateTime
import org.junit.Assert.assertEquals
import org.junit.Test

class MainActivityStartupLockTest {
    private val now = ZonedDateTime.parse("2026-08-02T12:00:00Z")

    @Test
    fun elapsedWallClockCannotClearAndroidLock() {
        val snapshot = StoredLockState(
            revision = 42L,
            lockedUntil = "2026-08-02T11:59:59Z",
            message = "old",
            imageUrl = "old-image",
        )

        assertEquals(StartupLockAction.SHOW, startupLockAction(snapshot, now))
        assertEquals(null, startupLockCleanupRevision(snapshot, now))
    }

    @Test
    fun currentAndMalformedTimestampsBothPreserveLockIntent() {
        val current = StoredLockState(
            revision = 7L,
            lockedUntil = "2026-08-02T12:00:01Z",
        )
        val malformed = StoredLockState(
            revision = 8L,
            lockedUntil = "not-a-timestamp",
        )

        assertEquals(StartupLockAction.SHOW, startupLockAction(current, now))
        assertEquals(StartupLockAction.SHOW, startupLockAction(malformed, now))
        assertEquals(null, startupLockCleanupRevision(malformed, now))
    }
}
