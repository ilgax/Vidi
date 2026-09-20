package com.vidi.android.data.local

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Test

class DeviceStoreEnrollmentIdentityTest {
    @Test
    fun `enrollment creates a fresh generation and clears with identity`() = runBlocking {
        val backingStore = EnrollmentPreferencesDataStore()
        val store = DeviceStore(backingStore)

        store.saveDeviceData("token-A")
        val first = store.ensureEnrollmentIdentity()
        assertNotNull(first)
        assertEquals("token-A", first!!.token)

        // Re-enrollment always gets a distinct generation, even for the same
        // signed token payload.
        store.saveDeviceData("token-A")
        val second = store.ensureEnrollmentIdentity()
        assertNotNull(second)
        assertNotEquals(first.generation, second!!.generation)

        store.clear()
        assertNull(store.ensureEnrollmentIdentity())
        assertNull(store.enrollmentIdentityFlow.first())
    }

    @Test
    fun `legacy enrolled device lazily receives one stable generation`() = runBlocking {
        val backingStore = EnrollmentPreferencesDataStore()
        val store = DeviceStore(backingStore)
        store.saveDeviceData("legacy-token")
        backingStore.updateData { prefs ->
            val mutable = prefs.toMutablePreferences()
            mutable.remove(DeviceStore.ENROLLMENT_GENERATION)
            mutable
        }

        val first = store.ensureEnrollmentIdentity()
        val second = store.ensureEnrollmentIdentity()

        assertNotNull(first)
        assertEquals(first, second)
    }
}

private class EnrollmentPreferencesDataStore : DataStore<Preferences> {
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
