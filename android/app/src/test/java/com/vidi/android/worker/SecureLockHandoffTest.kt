package com.vidi.android.worker

import com.vidi.android.data.local.StoredLockState
import com.vidi.android.data.local.UNENROLLED_LOCK_REVISION
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * Direct Boot handoff ordering regression: an active device-protected marker
 * must be adopted into the enforcer before any runtime callback can reconcile
 * the surface as unlocked.
 */
class SecureLockHandoffTest {
    private class Platform : SecureLockPlatform {
        val calls = mutableListOf<String>()
        val observedSurfaces = mutableListOf<SecureLockSurface>()

        /** The pre-armed Direct Boot surface is already attached. */
        var attachedSurface = SecureLockSurface.ACCESSIBILITY
        var available = SecureLockSurface.ACCESSIBILITY
        var admin = true
        var locked = false

        override fun attach(state: StoredLockState): SecureLockSurface {
            calls += "attach"
            if (attachedSurface == SecureLockSurface.NONE) attachedSurface = available
            observedSurfaces += attachedSurface
            return attachedSurface
        }

        override fun remove() {
            calls += "remove"
            attachedSurface = SecureLockSurface.NONE
            observedSurfaces += attachedSurface
        }

        override fun adminActive() = admin
        override fun keyguardLocked() = locked
        override fun elapsedRealtime() = 0L
        override fun lockNow(): Boolean { calls += "lockNow"; return true }
        override fun scheduleReconcile(delayMillis: Long) { calls += "schedule" }
    }

    @Test
    fun restoredLockReportsSystemLockFromKeyguardWithoutPolling() {
        for (keyguardLocked in listOf(true, false)) {
            val platform = Platform().apply { locked = keyguardLocked }
            val enforcer = SecureLockEnforcer(platform)
            initializeSecureLockHandoff(
                marker = SecureLockMarker(revision = 51, active = true),
                enforcer = enforcer,
                adoptRuntimeCallbacks = { enforcer.reconcile() },
            )
            assertFalse(platform.calls.contains("lockNow"))
            assertFalse("hydrated intent must not poll every second", platform.calls.contains("schedule"))
            assertEquals(keyguardLocked, enforcer.systemLockSucceeded)
            platform.locked = true
            enforcer.reconcile()
            assertTrue(enforcer.systemLockSucceeded)
        }
    }

    @Test
    fun activeDirectBootMarkerIsAdoptedBeforeRuntimeCallbacksCanReconcileTheSurface() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)
        var stateAtAccessibilityAdoption: StoredLockState? = null

        initializeSecureLockHandoff(
            marker = SecureLockMarker(revision = 51, active = true),
            enforcer = enforcer,
            adoptRuntimeCallbacks = {
                // Models accessibilityConnected() -> reconcileLock() running
                // while the pre-armed Direct Boot Accessibility surface is
                // still attached. It must observe a locked enforcer.
                stateAtAccessibilityAdoption = enforcer.state
                enforcer.reconcile()
            },
        )

        assertEquals(StoredLockState(51, "indefinite"), stateAtAccessibilityAdoption)
        assertFalse("the pre-armed blocker must never be removed", platform.calls.contains("remove"))
        assertTrue("the pre-armed surface must remain attached", platform.observedSurfaces.isNotEmpty())
        assertTrue(platform.observedSurfaces.none { it == SecureLockSurface.NONE })
        assertEquals(SecureLockSurface.ACCESSIBILITY, platform.attachedSurface)
        assertEquals(SecureLockSurface.ACCESSIBILITY, enforcer.surface)
        assertEquals("indefinite", enforcer.state.lockedUntil)
        assertFalse("restored Accessibility containment must not relock after the boot PIN", platform.calls.contains("lockNow"))
    }

    @Test
    fun fullCredentialPresentationUpdatesInPlaceWithoutDroppingTheBlocker() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)

        initializeSecureLockHandoff(
            marker = SecureLockMarker(revision = 51, active = true),
            enforcer = enforcer,
            adoptRuntimeCallbacks = { enforcer.reconcile() },
        )

        enforcer.committed(
            StoredLockState(51, "indefinite", "Teacher message", "https://example.test/image"),
        )

        assertFalse(platform.calls.contains("remove"))
        assertTrue(platform.observedSurfaces.none { it == SecureLockSurface.NONE })
        assertEquals(SecureLockSurface.ACCESSIBILITY, enforcer.surface)
        assertEquals("Teacher message", enforcer.state.message)
        assertEquals("https://example.test/image", enforcer.state.imageUrl)
    }

    @Test
    fun inactiveDirectBootMarkerStillAllowsTheUnlockedCleanupPath() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)

        initializeSecureLockHandoff(
            marker = SecureLockMarker(revision = 51, active = false),
            enforcer = enforcer,
            adoptRuntimeCallbacks = { enforcer.reconcile() },
        )

        assertEquals("remove", platform.calls.last())
        assertEquals(SecureLockSurface.NONE, enforcer.surface)
        assertNull(enforcer.state.lockedUntil)
    }

    @Test
    fun missingMarkerDoesNotHydrateAnUnlockedRevisionIntoTheEnforcer() {
        val platform = Platform()
        val enforcer = SecureLockEnforcer(platform)

        initializeSecureLockHandoff(
            marker = null,
            enforcer = enforcer,
            adoptRuntimeCallbacks = {},
        )

        // A fresh identity must still accept its first lock at revision 0.
        assertEquals(StoredLockState(revision = UNENROLLED_LOCK_REVISION), enforcer.state)
        enforcer.committed(StoredLockState(0, "indefinite"))
        assertEquals("indefinite", enforcer.state.lockedUntil)
    }
}
