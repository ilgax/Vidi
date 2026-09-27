package com.vidi.android.data.local

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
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

class DeviceStoreLockPersistenceTest {
    @Test
    fun developerSettingsApplyAtomicallyAndSurviveRestartWithoutRollback() = runBlocking {
        val backing = InMemoryPreferencesDataStore()
        val store = DeviceStore(backing)
        val desired = com.vidi.android.data.api.DevSettings(true, true, true, listOf("com.example.b", "com.example.a", "com.example.b"))
        store.applyDevSettings(11, desired)
        assertTrue(store.devModeFlow.first())
        assertTrue(store.bypassBlockingFlow.first())
        assertTrue(store.stealthModeFlow.first())
        assertEquals(setOf("com.example.a", "com.example.b"), store.hiddenScreenTimePackagesFlow.first())
        val restarted = DeviceStore(backing)
        assertEquals(11L, restarted.devSettingsRevisionFlow.first())
        assertTrue(runCatching { restarted.applyDevSettings(10, desired.copy(dev_mode = false)) }.isFailure)
        assertTrue(restarted.readDevSettings().dev_mode)
        restarted.applyDevSettings(12, com.vidi.android.data.api.DevSettings())
        assertEquals(com.vidi.android.data.api.DevSettings(), restarted.readDevSettings())
        assertEquals(12L, restarted.devSettingsRevisionFlow.first())
    }

    @Test
    fun newerRevisionWinsConcurrentOutOfOrderCommands() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        val store = DeviceStore(backingStore)

        assertTrue(store.applyLockState(lock(20, message = "new"), allowEqualRevision = false).applied)
        val results = coroutineScope {
            listOf(18L, 19L, 20L).map { revision ->
                async(Dispatchers.Default) {
                    store.applyLockState(
                        lock(revision, message = "revision-$revision"),
                        allowEqualRevision = false,
                    )
                }
            }.awaitAll()
        }

        assertTrue(results.all { it.status != LockStateUpdateStatus.APPLIED })
        assertEquals(lock(20, message = "new"), store.lockStateFlow.first())
    }

    @Test
    fun duplicateCommandIsUnchangedAndCannotReplaceCompleteSnapshot() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        val store = DeviceStore(backingStore)
        val original = lock(7, message = "original", imageUrl = "https://example.test/one")

        assertEquals(
            LockStateUpdateStatus.APPLIED,
            store.applyLockState(original, allowEqualRevision = false).status,
        )
        assertEquals(
            LockStateUpdateStatus.UNCHANGED,
            store.applyLockState(
                original.copy(message = "transient duplicate"),
                allowEqualRevision = false,
            ).status,
        )
        assertEquals(original, store.lockStateFlow.first())
    }

    @Test
    fun legacySaveCannotReduceTheLastAppliedRevision() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        val store = DeviceStore(backingStore)

        store.applyLockState(lock(9, message = "new"), allowEqualRevision = false)
        store.saveLockState(until = "indefinite", message = "old", revision = 8)

        assertEquals(lock(9, message = "new"), store.lockStateFlow.first())
    }

    @Test
    fun unlockClearsContentButRetainsRevisionAndRejectsOlderLock() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        val store = DeviceStore(backingStore)

        store.applyLockState(lock(11, message = "locked"), allowEqualRevision = false)
        assertEquals(
            LockStateUpdateStatus.APPLIED,
            store.applyLockState(
                StoredLockState(revision = 12),
                allowEqualRevision = false,
            ).status,
        )

        assertEquals(StoredLockState(revision = 12), store.lockStateFlow.first())
        assertEquals(
            LockStateUpdateStatus.STALE,
            store.applyLockState(lock(11, message = "old lock"), allowEqualRevision = false).status,
        )
        assertEquals(StoredLockState(revision = 12), store.lockStateFlow.first())
    }

    @Test
    fun localExpiryCannotClearEvenItsOwnRevision() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        val store = DeviceStore(backingStore)

        store.applyLockState(lock(4, message = "old"), allowEqualRevision = false)
        store.applyLockState(lock(5, message = "new"), allowEqualRevision = false)

        assertFalse(store.clearLockStateAtRevision(4))
        assertEquals(lock(5, message = "new"), store.lockStateFlow.first())
        assertFalse(store.clearLockStateAtRevision(5))
        assertEquals(lock(5, message = "new"), store.lockStateFlow.first())
    }

    @Test
    fun recreatedStoreReadsTheCompletePersistedSnapshot() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        val firstStore = DeviceStore(backingStore)
        val expected = lock(31, message = "survives restart", imageUrl = "https://example.test/image")

        firstStore.applyLockState(expected, allowEqualRevision = false)

        val recreatedStore = DeviceStore(backingStore)
        assertEquals(expected, recreatedStore.lockStateFlow.first())
    }

    @Test
    fun devPortalBlockedDefaultsToFalse() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())
        assertFalse(store.devPortalBlockedFlow.first())
    }

    @Test
    fun saveDevPortalBlockedPersistsTrueThenRestoresFalse() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())

        store.saveDevPortalBlocked(true)
        assertTrue(store.devPortalBlockedFlow.first())

        store.saveDevPortalBlocked(false)
        assertFalse(store.devPortalBlockedFlow.first())
    }

    @Test
    fun devPortalBlockedSurvivesStoreRecreation() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        DeviceStore(backingStore).saveDevPortalBlocked(true)

        assertTrue(DeviceStore(backingStore).devPortalBlockedFlow.first())
    }

    @Test
    fun blockingBypassDefaultsOffPersistsAndSurvivesStoreRecreation() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        val store = DeviceStore(backingStore)

        assertFalse(store.bypassBlockingFlow.first())

        store.saveBypassBlocking(true)
        assertTrue(store.bypassBlockingFlow.first())
        assertTrue(DeviceStore(backingStore).bypassBlockingFlow.first())

        DeviceStore(backingStore).saveBypassBlocking(false)
        assertFalse(store.bypassBlockingFlow.first())
    }

    @Test
    fun stealthModeDefaultsOffAndPersists() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())

        assertFalse(store.stealthModeFlow.first())

        store.saveStealthMode(true)
        assertTrue(store.stealthModeFlow.first())

        store.saveStealthMode(false)
        assertFalse(store.stealthModeFlow.first())
    }

    @Test
    fun hiddenPackagesPersistAcrossSavesAndEmptyClears() = runBlocking {
        val store = DeviceStore(InMemoryPreferencesDataStore())

        assertEquals(emptySet<String>(), store.hiddenScreenTimePackagesFlow.first())

        store.saveHiddenScreenTimePackages(setOf("com.instagram.android", "com.whatsapp"))
        assertEquals(
            setOf("com.instagram.android", "com.whatsapp"),
            store.hiddenScreenTimePackagesFlow.first(),
        )

        store.saveHiddenScreenTimePackages(setOf("com.google.android.youtube"))
        assertEquals(
            setOf("com.google.android.youtube"),
            store.hiddenScreenTimePackagesFlow.first(),
        )

        store.saveHiddenScreenTimePackages(emptySet())
        assertEquals(emptySet<String>(), store.hiddenScreenTimePackagesFlow.first())
    }

    @Test
    fun hiddenPackagesSurviveStoreRecreation() = runBlocking {
        val backingStore = InMemoryPreferencesDataStore()
        DeviceStore(backingStore).saveHiddenScreenTimePackages(setOf("com.instagram.android"))

        assertEquals(
            setOf("com.instagram.android"),
            DeviceStore(backingStore).hiddenScreenTimePackagesFlow.first(),
        )
    }

    private fun lock(
        revision: Long,
        message: String? = null,
        imageUrl: String? = null,
    ) = StoredLockState(
        revision = revision,
        lockedUntil = "indefinite",
        message = message,
        imageUrl = imageUrl,
    )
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
