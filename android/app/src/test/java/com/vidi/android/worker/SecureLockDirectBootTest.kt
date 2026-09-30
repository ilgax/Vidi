package com.vidi.android.worker

import com.vidi.android.data.local.StoredLockState
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SecureLockDirectBootTest {
    @Test fun activeMarkerRequestsDirectBootEnforcementWithGenericPresentationOnly() {
        val state = directBootSecureLockState(SecureLockMarker(revision = 51, active = true))

        assertEquals(StoredLockState(revision = 51, lockedUntil = "indefinite"), state)
        assertNull(state!!.message)
        assertNull(state.imageUrl)
    }

    @Test fun bootOverrideRequiresCompleteBindingAndMatchingRevision() {
        assertNotNull(directBootSecureLockState(SecureLockMarker(51, true, 51)))
        assertNotNull(directBootSecureLockState(SecureLockMarker(51, true, 51, "invalid")))
        assertNotNull(directBootSecureLockState(SecureLockMarker(52, true, 51, "a".repeat(64))))
        assertNull(directBootSecureLockState(SecureLockMarker(51, true, 51, "a".repeat(64))))
    }

    @Test fun inactiveOrMissingMarkerDoesNothing() {
        assertNull(directBootSecureLockState(SecureLockMarker(revision = 51, active = false)))
        assertNull(directBootSecureLockState(null))
    }

    @Test fun newerUnlockedStatePreventsStaleLockResurrectionAtHandoff() {
        // The credential store already accepted a newer Unlock while the
        // device-protected marker still carries the older active lock.
        assertEquals(
            StoredLockState(52),
            recoverSecureLockState(StoredLockState(52), SecureLockMarker(51, true)),
        )
        // A newer unlocked marker beats an interrupted stale credential write.
        assertEquals(
            StoredLockState(52),
            recoverSecureLockState(StoredLockState(51, "indefinite"), SecureLockMarker(52, false)),
        )
    }

    @Test fun handoffKeepsActiveIntentFromMarkerWhenCredentialsAreEmpty() {
        val recovered = recoverSecureLockState(StoredLockState(), SecureLockMarker(51, true))

        assertEquals(StoredLockState(51, "indefinite"), recovered)
        assertTrue(recovered.lockedUntil != null)
    }
}
