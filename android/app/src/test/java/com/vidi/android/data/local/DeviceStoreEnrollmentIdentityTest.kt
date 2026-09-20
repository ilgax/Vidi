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
    fun `enrollment persists the server generation and clear removes it`() = runBlocking {
        val store = DeviceStore(EnrollmentPreferencesDataStore())

        store.saveDeviceData("token-A", "generation-A")
        val identity = store.enrollmentIdentity()
        assertNotNull(identity)
        assertEquals("token-A", identity!!.token)
        assertEquals("generation-A", identity.generation)

        // Re-enrollment with the same signed token payload rotates the server
        // generation.
        store.saveDeviceData("token-A", "generation-B")
        val rotated = store.enrollmentIdentity()
        assertNotNull(rotated)
        assertEquals("generation-B", rotated!!.generation)
        assertNotEquals(identity.generation, rotated.generation)

        store.clear()
        assertNull(store.enrollmentIdentity())
    }

    @Test
    fun `missing server generation disables the media identity`() = runBlocking {
        val store = DeviceStore(EnrollmentPreferencesDataStore())

        store.saveDeviceData("legacy-token", null)

        assertNull(store.enrollmentIdentity())
        assertNull(store.enrollmentIdentityFlow.first())
    }

    @Test
    fun `heartbeat-learned generation binds an existing enrollment`() = runBlocking {
        val store = DeviceStore(EnrollmentPreferencesDataStore())
        store.saveDeviceData("existing-token", null)
        assertNull(store.enrollmentIdentity())

        store.saveEnrollmentGeneration("learned-generation")

        val identity = store.enrollmentIdentity()
        assertNotNull(identity)
        assertEquals("existing-token", identity!!.token)
        assertEquals("learned-generation", identity.generation)
    }

    @Test
    fun `learned generation is ignored without a device token`() = runBlocking {
        val store = DeviceStore(EnrollmentPreferencesDataStore())

        store.saveEnrollmentGeneration("orphan-generation")

        assertNull(store.enrollmentIdentity())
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
