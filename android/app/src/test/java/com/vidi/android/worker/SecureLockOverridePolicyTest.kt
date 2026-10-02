package com.vidi.android.worker

import com.vidi.android.data.local.StoredLockState
import org.junit.Assert.*
import org.junit.Test

class SecureLockOverridePolicyTest {
    private class Platform : SecureLockPlatform {
        var surface = SecureLockSurface.ACCESSIBILITY
        var now = 0L
        var locked = true
        var locks = 0
        var attached = false
        var contained = true
        val deadlines = mutableListOf<Long>()
        override fun attach(state: StoredLockState): SecureLockSurface { attached = surface != SecureLockSurface.NONE; return surface }
        override fun remove() { attached = false }
        override fun adminActive() = true
        override fun keyguardLocked() = locked
        override fun elapsedRealtime() = now
        override fun lockNow(): Boolean { locks++; return true }
        override fun scheduleReconcile(delayMillis: Long) { deadlines += now + delayMillis }
        override fun ceremonyContained() = contained
    }
    private val lock = StoredLockState(84, "indefinite")
    private fun started(surface: SecureLockSurface): Pair<Platform, SecureLockEnforcer> {
        val platform = Platform().apply { this.surface = surface }
        return platform to SecureLockEnforcer(platform).also { it.committed(lock); platform.locked = false; it.reconcile() }
    }
    private fun taps(p: Platform, e: SecureLockEnforcer, count: Int = 10): Boolean {
        var opened = false
        repeat(count) { e.artworkDown(); opened = e.artworkTap(); p.now += 100 }
        return opened
    }

    @Test fun accessibilityKeyguardDismissalKeepsBlockerAndDoesNotRelock() {
        val (p, e) = started(SecureLockSurface.ACCESSIBILITY)
        val initial = p.locks
        repeat(50) { p.now += 500; e.reconcile() }
        assertEquals(initial, p.locks)
        assertTrue(p.attached)
        assertTrue(e.state.effectiveLocked)
    }

    @Test fun applicationUnlockHasTwoSecondDeadlineWithContinuousBlocker() {
        val (p, e) = started(SecureLockSurface.APPLICATION)
        assertEquals(1, p.locks)
        p.now = 1999; e.reconcile(); assertEquals(1, p.locks); assertTrue(p.attached)
        p.now = 2000; e.reconcile(); assertEquals(2, p.locks); assertTrue(p.attached)
    }

    @Test fun firstArtworkDownPausesRelockAndDeadlineNeverSlides() {
        val (p, e) = started(SecureLockSurface.APPLICATION)
        p.now = 1500; e.artworkDown()
        p.now = 2100; e.reconcile(); assertEquals(1, p.locks)
        repeat(9) { p.now = 2500L + it * 900; e.artworkDown(); assertFalse(e.artworkTap()) }
        p.now = 11499; e.reconcile(); assertEquals(1, p.locks)
        p.now = 11500; e.reconcile(); assertEquals(2, p.locks)
        assertNull(e.ceremonyRevision)
        assertTrue(p.attached)
    }

    @Test fun tenConsecutiveTapsOpenButFewerAndExpiredTapsDoNot() {
        for (surface in listOf(SecureLockSurface.ACCESSIBILITY, SecureLockSurface.APPLICATION)) {
            val (p, e) = started(surface)
            assertFalse(taps(p, e, 9)); assertNull(e.ceremonyRevision)
            e.artworkDown(); assertTrue(e.artworkTap()); assertEquals(84L, e.ceremonyRevision)
        }
        val (p, e) = started(SecureLockSurface.APPLICATION)
        e.artworkDown(); p.now = 10000; e.reconcile()
        assertFalse(e.artworkTap()); assertNull(e.ceremonyRevision)
    }

    @Test fun accessibilityBlockerAboveLockedKeyguardStillOpensOverride() {
        // TYPE_ACCESSIBILITY_OVERLAY covers the keyguard, which therefore stays locked.
        val (p, e) = started(SecureLockSurface.ACCESSIBILITY)
        p.locked = true; e.reconcile()
        assertTrue(taps(p, e)); assertEquals(84L, e.ceremonyRevision)
    }

    @Test fun applicationBlockerBelowLockedKeyguardIgnoresTaps() {
        val (p, e) = started(SecureLockSurface.APPLICATION)
        p.locked = true; e.reconcile()
        assertFalse(taps(p, e)); assertNull(e.ceremonyRevision)
    }

    @Test fun onlyHomeOrLaunchableAppsLeaveADelegatedOverride() {
        val home = setOf("com.android.launcher3")
        val launchable = setOf("com.android.settings", "com.example.game", "com.google.android.gms")
        fun leaves(pkg: String) = leavesLocalOverride(pkg, "com.vidi.android", home) { it in launchable }
        assertTrue(leaves("com.android.launcher3"))
        assertTrue(leaves("com.example.game"))
        assertTrue(leaves("com.android.settings"))
        assertFalse(leaves("com.vidi.android"))
        assertFalse(leaves("com.google.android.gms"))
        assertFalse(leaves("com.android.credentialmanager"))
        assertFalse(leaves("com.android.systemui"))
    }

    @Test fun noOverlayAndAccessibilityFallbackUseConservativeSystemLocking() {
        val (p, e) = started(SecureLockSurface.ACCESSIBILITY)
        p.surface = SecureLockSurface.APPLICATION; e.reconcile()
        p.now = 2000; e.reconcile(); assertEquals(2, p.locks)
        p.surface = SecureLockSurface.NONE; p.now = 3000; e.reconcile(); assertEquals(3, p.locks)
    }

    @Test fun successOnlyOverridesCurrentRevisionAndDoesNotRewriteTeacherState() {
        val (p, e) = started(SecureLockSurface.ACCESSIBILITY)
        e.committed(lock.copy(overrideRevision = 84))
        assertFalse(e.state.effectiveLocked); assertFalse(p.attached)
        assertEquals("indefinite", e.state.lockedUntil)
        e.committed(StoredLockState(85, "indefinite", overrideRevision = 84))
        assertTrue(e.state.effectiveLocked); assertTrue(p.attached)
    }

    @Test fun cancelFailureTimeoutContainmentLossAndNewRevisionRevokeCeremony() {
        for (cause in listOf("cancel", "timeout", "activity", "surface", "revision")) {
            val (p, e) = started(SecureLockSurface.ACCESSIBILITY)
            assertTrue(taps(p, e))
            val before = p.locks
            when (cause) {
                "cancel" -> e.cancelCeremony()
                "timeout" -> { p.now += 60000; e.reconcile() }
                "activity" -> { p.contained = false; e.reconcile() }
                "surface" -> { p.surface = SecureLockSurface.APPLICATION; e.reconcile() }
                "revision" -> e.committed(lock.copy(revision = 85))
            }
            assertNull(e.ceremonyRevision)
            assertTrue(e.state.effectiveLocked)
            assertTrue(p.locks > before)
        }
    }

    @Test fun processLossHasNoPersistedCeremonyException() {
        val (p, e) = started(SecureLockSurface.APPLICATION)
        assertTrue(taps(p, e))
        val restored = SecureLockEnforcer(p)
        restored.committed(lock)
        assertNull(restored.ceremonyRevision)
        assertTrue(restored.state.effectiveLocked)
        assertTrue(p.attached)
    }
}
