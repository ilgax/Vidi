package com.vidi.android.worker

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import com.vidi.android.data.api.DesiredLockState
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.StoredLockState
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class SecureLockPersistenceTest {
    private class Memory : DataStore<Preferences> {
        override val data = MutableStateFlow<Preferences>(emptyPreferences())
        var failAfterTransform = false
        override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences {
            val next = transform(data.value)
            if (failAfterTransform) throw IllegalStateException("simulated interrupted credential write")
            data.value = next
            return next
        }
    }
    private class Marker : SecureLockMarkerPersistence {
        var value: SecureLockMarker? = null
        override fun read() = value
        override fun commit(state: StoredLockState) { value = SecureLockMarker(state.revision, state.lockedUntil != null) }
    }

    @Test fun interruptedCredentialWriteRecoversMinimalCommittedLock() = runBlocking {
        val memory = Memory().apply { failAfterTransform = true }
        val marker = Marker()
        val store = DeviceStore(memory, secureLockMarker = marker)
        assertTrue(runCatching {
            LockStateReconciler(store).applyAuthoritative(DesiredLockState(51, "indefinite", "sensitive", "image"))
        }.isFailure)
        assertEquals(SecureLockMarker(51, true), marker.value)
        val restarted = DeviceStore(memory, secureLockMarker = marker)
        assertEquals(StoredLockState(51, "indefinite"), restarted.lockStateFlow.first())
        memory.failAfterTransform = false
        LockStateReconciler(restarted).applyAuthoritative(DesiredLockState(51, "indefinite", "sensitive", "image"))
        assertEquals(StoredLockState(51, "indefinite", "sensitive", "image"), restarted.lockStateFlow.first())
        assertFalse(LockStateReconciler(restarted).applyAuthoritative(DesiredLockState(50)).applied)
        assertEquals("indefinite", restarted.lockStateFlow.first().lockedUntil)
        LockStateReconciler(restarted).applyAuthoritative(DesiredLockState(52))
        assertEquals(SecureLockMarker(52, false), marker.value)
        assertNull(DeviceStore(memory, secureLockMarker = marker).lockStateFlow.first().lockedUntil)
    }

    @Test fun unlockMarkerCannotRestoreOldCredentialLockAfterInterruptedWrite() = runBlocking {
        val memory = Memory()
        val marker = Marker()
        val store = DeviceStore(memory, secureLockMarker = marker)
        val reconciler = LockStateReconciler(store)
        reconciler.applyAuthoritative(DesiredLockState(51, "indefinite"))
        memory.failAfterTransform = true
        assertTrue(runCatching { reconciler.applyAuthoritative(DesiredLockState(52)) }.isFailure)
        assertEquals(StoredLockState(52), DeviceStore(memory, secureLockMarker = marker).lockStateFlow.first())
    }

    @Test fun localCleanupAndEnrollmentTeardownCannotUnlock() = runBlocking {
        val store = DeviceStore(Memory(), secureLockMarker = Marker())
        LockStateReconciler(store).applyAuthoritative(DesiredLockState(51, "2020-01-01T00:00:00Z"))
        store.clearLockState()
        store.clearLockStateAtRevision(51)
        store.clear()
        assertEquals(StoredLockState(51, "indefinite"), store.lockStateFlow.first())
    }

    @Test fun olderMarkerNeverOverridesNewerPersistedUnlock() {
        assertEquals(StoredLockState(52), recoverSecureLockState(StoredLockState(52), SecureLockMarker(51, true)))
    }
}
