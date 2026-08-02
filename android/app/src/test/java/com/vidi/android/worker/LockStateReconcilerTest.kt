package com.vidi.android.worker

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import com.vidi.android.data.api.DesiredLockState
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.StoredLockState
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZonedDateTime

class LockStateReconcilerTest {
    @Test
    fun firebaseReportsAppliedStaleAndUnchangedWithoutRegressingState() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())
        val reconciler = LockStateReconciler(store)
        val lock = DesiredLockState(
            revision = 8,
            locked_until = "indefinite",
            message = "authoritative",
            image_url = "https://example.test/lock",
        )

        assertEquals(LockReconcileStatus.APPLIED, reconciler.applyFirebase(lock).status)
        assertEquals(
            LockReconcileStatus.UNCHANGED,
            reconciler.applyFirebase(lock.copy(message = "duplicate payload")).status,
        )
        assertFalse(reconciler.applyFirebase(lock).applied)
        assertEquals(
            LockReconcileStatus.STALE,
            reconciler.applyFirebase(lock.copy(revision = 7, message = "old")).status,
        )
        assertEquals(
            StoredLockState(
                revision = 8,
                lockedUntil = "indefinite",
                message = "authoritative",
                imageUrl = "https://example.test/lock",
            ),
            store.lockStateFlow.first(),
        )
    }

    @Test
    fun authoritativeHeartbeatCanRestoreEqualRevisionAfterExpiryClear() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())
        val reconciler = LockStateReconciler(store)
        val lock = DesiredLockState(revision = 12, locked_until = "indefinite")

        reconciler.applyFirebase(lock)
        assertTrue(store.clearLockStateAtRevision(12))

        val result = reconciler.applyAuthoritative(lock)

        assertEquals(LockReconcileStatus.APPLIED, result.status)
        assertTrue(result.locked)
        assertEquals(lock.locked_until, store.lockStateFlow.first().lockedUntil)
    }

    @Test
    fun authoritativeEqualRevisionExposesStoredStateForRestartPresentation() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())
        val reconciler = LockStateReconciler(store)
        val lock = DesiredLockState(
            revision = 15,
            locked_until = "indefinite",
            message = "persisted lock",
            image_url = "https://example.test/restart",
        )

        assertEquals(LockReconcileStatus.APPLIED, reconciler.applyFirebase(lock).status)

        val result = LockStateReconciler(store).applyAuthoritative(lock)

        assertEquals(LockReconcileStatus.UNCHANGED, result.status)
        assertTrue(result.applied)
        assertTrue(result.locked)
        assertEquals(lock.locked_until, result.until)
        assertEquals(lock.message, result.message)
        assertEquals(lock.image_url, result.imageUrl)
    }

    @Test
    fun expiredIncomingStateIsUnlockedWithoutReducingRevision() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())
        val reconciler = LockStateReconciler(store)
        reconciler.applyFirebase(DesiredLockState(revision = 20, locked_until = "indefinite"))

        val result = reconciler.applyAuthoritative(
            DesiredLockState(
                revision = 21,
                locked_until = ZonedDateTime.now().minusSeconds(1).toString(),
                message = "expired",
                image_url = "https://example.test/expired",
            ),
        )

        assertEquals(LockReconcileStatus.APPLIED, result.status)
        assertFalse(result.locked)
        assertEquals(StoredLockState(revision = 21), store.lockStateFlow.first())
    }
}

private class InMemoryPreferencesDataStore : DataStore<Preferences> {
    private val mutex = Mutex()
    private val state = MutableStateFlow<Preferences>(emptyPreferences())

    override val data: Flow<Preferences> = state

    override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
        mutex.withLock {
            val updated = transform(state.value)
            state.value = updated
            updated
        }
}
