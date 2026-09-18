package com.vidi.android.worker

import com.vidi.android.data.local.StoredLockState
import com.vidi.android.data.local.UNENROLLED_LOCK_REVISION
import org.junit.Assert.*
import org.junit.Test

class SecureLockEnforcerTest {
    private class Platform : SecureLockPlatform {
        val calls = mutableListOf<String>()
        var available = SecureLockSurface.ACCESSIBILITY
        var admin = true
        var locked = false
        var now = 0L
        var lockSucceeds = true
        override fun attach(state: StoredLockState): SecureLockSurface { calls += "attach"; return available }
        override fun remove() { calls += "remove" }
        override fun adminActive() = admin
        override fun keyguardLocked() = locked
        override fun elapsedRealtime() = now
        override fun lockNow(): Boolean { calls += "lockNow"; return lockSucceeds }
    }
    private val lock = StoredLockState(51, "indefinite", "Teacher message", "https://example.test/image")

    @Test fun surfacePreferenceUsesAccessibilityEvenWithoutNormalOverlayPermission() {
        assertEquals(SecureLockSurface.ACCESSIBILITY, preferredSecureLockSurface(true, true))
        assertEquals(SecureLockSurface.ACCESSIBILITY, preferredSecureLockSurface(true, false))
        assertEquals(SecureLockSurface.APPLICATION, preferredSecureLockSurface(false, true))
        assertEquals(SecureLockSurface.NONE, preferredSecureLockSurface(false, false))
    }

    @Test fun persistedLockAttachesBeforeSystemLockWithoutNotificationOrNetwork() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)
        platform.calls += "persist"
        enforcer.committed(lock)
        assertEquals(listOf("persist", "attach", "lockNow"), platform.calls)
        assertEquals(lock, enforcer.state)
        assertEquals(SecureLockSurface.ACCESSIBILITY, enforcer.surface)
    }

    @Test fun attachmentMustBeObservedBeforeLockNow() {
        val platform = Platform().apply { available = SecureLockSurface.ATTACHING }
        val enforcer = SecureLockEnforcer(platform)
        enforcer.committed(lock)
        assertEquals(listOf("attach"), platform.calls)
        platform.available = SecureLockSurface.ACCESSIBILITY
        enforcer.reconcile()
        assertEquals(listOf("attach", "attach", "lockNow"), platform.calls)
    }

    @Test fun missingAccessibilityUsesApplicationSurfaceAndStillSystemLocks() {
        val platform = Platform().apply { available = SecureLockSurface.APPLICATION }
        val enforcer = SecureLockEnforcer(platform)
        enforcer.committed(lock)
        assertEquals(SecureLockSurface.APPLICATION, enforcer.surface)
        assertTrue(enforcer.systemLockSucceeded)
        assertEquals(listOf("attach", "lockNow"), platform.calls)
    }

    @Test fun noSurfaceStillCallsLockNowAndMissingAdminKeepsBlocker() {
        val platform = Platform().apply { available = SecureLockSurface.NONE }
        val enforcer = SecureLockEnforcer(platform)
        enforcer.committed(lock)
        assertEquals(listOf("attach", "lockNow"), platform.calls)
        val noAdmin = Platform().apply { admin = false }
        val degraded = SecureLockEnforcer(noAdmin)
        degraded.committed(lock)
        assertEquals(listOf("attach"), noAdmin.calls)
        assertFalse(degraded.systemLockSucceeded)
        assertEquals(lock, degraded.state)
    }

    @Test fun duplicateWindowsAreDebouncedAndAuthenticationRelocksLocally() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)
        enforcer.committed(lock)
        repeat(20) { enforcer.reconcile() }
        assertEquals(1, platform.calls.count { it == "lockNow" })
        platform.locked = true
        enforcer.reconcile()
        platform.locked = false
        enforcer.reconcile()
        assertEquals(2, platform.calls.count { it == "lockNow" })
        assertEquals("attach", platform.calls[platform.calls.lastIndex - 1])
    }

    @Test fun staleAndEqualUnlockCannotReleaseAndNewerUnlockRemovesSurface() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)
        enforcer.committed(lock)
        enforcer.committed(StoredLockState(50))
        enforcer.committed(StoredLockState(51))
        assertEquals(lock, enforcer.state)
        assertFalse(platform.calls.contains("remove"))
        enforcer.committed(StoredLockState(52))
        assertNull(enforcer.state.lockedUntil)
        assertEquals(SecureLockSurface.NONE, enforcer.surface)
        assertEquals("remove", platform.calls.last())
        enforcer.committed(lock)
        assertNull(enforcer.state.lockedUntil)
    }

    @Test fun localTimeRebootAndLostTransportCannotExpireAcceptedLock() {
        for (unavailable in listOf("network", "FCM", "server", "VPN")) {
            val platform = Platform()
            val enforcer = SecureLockEnforcer(platform)
            enforcer.committed(lock)
            platform.now = Long.MAX_VALUE / 2
            enforcer.reconcile()
            assertEquals(unavailable, lock, enforcer.state)
            val restarted = SecureLockEnforcer(Platform())
            restarted.committed(recoverSecureLockState(StoredLockState(), SecureLockMarker(51, true)))
            assertEquals("indefinite", restarted.state.lockedUntil)
        }
    }

    @Test fun failedSystemCallIsReportedAndCanRetryOnLaterEvent() {
        val platform = Platform().apply { lockSucceeds = false }
        val enforcer = SecureLockEnforcer(platform)
        enforcer.committed(lock)
        assertFalse(enforcer.systemLockSucceeded)
        platform.lockSucceeds = true
        platform.now = 1_000
        enforcer.reconcile()
        assertTrue(enforcer.systemLockSucceeded)
    }

    @Test fun authoritativeUnenrollmentResetReleasesSurfaceAndAcceptsLowerNextEnrollmentRevision() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)
        enforcer.committed(lock)
        assertEquals(SecureLockSurface.ACCESSIBILITY, enforcer.surface)

        enforcer.resetForAuthoritativeUnenrollment()

        assertEquals(StoredLockState(revision = UNENROLLED_LOCK_REVISION), enforcer.state)
        assertEquals(SecureLockSurface.NONE, enforcer.surface)
        assertFalse(enforcer.systemLockSucceeded)
        assertEquals("remove", platform.calls.last())

        // The next enrollment may start at revision 0 or any lower revision.
        enforcer.committed(StoredLockState(0, "indefinite"))
        assertEquals(StoredLockState(0, "indefinite"), enforcer.state)
        assertEquals(SecureLockSurface.ACCESSIBILITY, enforcer.surface)
    }
}
