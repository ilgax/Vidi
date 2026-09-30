package com.vidi.android.data.local

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import com.vidi.android.data.api.LocalLockAuthorization
import com.vidi.android.data.api.LocalLockVerifier
import com.vidi.android.worker.*
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class LocalLockOverridePersistenceTest {
    private class Memory : DataStore<Preferences> {
        override val data = MutableStateFlow<Preferences>(emptyPreferences())
        var edits = 0
        var failAt: Int? = null
        override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences {
            val next = transform(data.value)
            edits++
            if (edits == failAt) error("Interrupted credential write")
            data.value = next
            return next
        }
    }
    private class Marker : SecureLockMarkerPersistence {
        var state: SecureLockMarker? = null
        override fun read() = state
        override fun commit(state: StoredLockState) {
            if (this.state?.revision?.let { it >= state.revision } == true) return
            this.state = SecureLockMarker(state.revision, state.lockedUntil != null,
                this.state?.overrideRevision, this.state?.enrollmentBinding)
        }
        override fun overrideCurrent(revision: Long, binding: String): Boolean {
            if (state?.revision != revision || state?.active != true) return false
            state = state!!.copy(overrideRevision = revision, enrollmentBinding = binding)
            return true
        }
        override fun invalidateOverride() { state = state?.copy(overrideRevision = null, enrollmentBinding = null) }
        override fun clearForAuthoritativeUnenrollment() { state = null }
    }
    private fun lease() = LocalOverrideLease(Long.MAX_VALUE, { 0L }, { true })
    private val identity = EnrollmentIdentity("signed-device", "generation-a")
    private val key = LocalLockVerifier("registered-reference", "credential", "public-key", -7,
        "vidi.example", listOf("android:apk-key-hash:release"), "developer-handle")
    private val authorization = LocalLockAuthorization(4, "device", identity.generation, key)
    private val lock = StoredLockState(84, "indefinite", "Teacher", "image")

    private suspend fun prepare(memory: Memory, marker: Marker): DeviceStore {
        val store = DeviceStore(memory, secureLockMarker = marker)
        store.saveDeviceData(identity.token, identity.generation)
        store.applyLockState(lock, true)
        assertTrue(store.syncLocalLockAuthorization(identity, authorization))
        return store
    }

    @Test fun successfulOverrideSurvivesRestartAndBootWithoutRewritingAuthoritativeLock() = runBlocking {
        val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
        assertTrue(store.overrideLocalLock(identity, 84, authorization, lease()))
        val restarted = DeviceStore(memory, secureLockMarker = marker)
        assertEquals(lock.copy(overrideRevision = 84), restarted.lockStateFlow.first())
        assertFalse(restarted.lockStateFlow.first().effectiveLocked)
        assertTrue(marker.state!!.active)
        assertNull(directBootSecureLockState(marker.state))
        val enforcer = SecureLockEnforcer(object : SecureLockPlatform {
            override fun attach(state: StoredLockState) = error("Overridden boot must not attach")
            override fun remove() {}
            override fun adminActive() = true
            override fun keyguardLocked() = true
            override fun elapsedRealtime() = 0L
            override fun lockNow() = error("Overridden boot must not relock")
        })
        initializeSecureLockHandoff(marker.state, enforcer)
        enforcer.reconcile()
        assertFalse(enforcer.state.effectiveLocked)
        assertEquals(1, restarted.pendingLocalOverrides().size)
        val equal = LockStateReconciler(restarted).applyAuthoritative(com.vidi.android.data.api.DesiredLockState(84, "indefinite", "Updated message"))
        assertFalse(equal.locked)
        assertFalse(restarted.lockStateFlow.first().effectiveLocked)
        restarted.applyLockState(lock.copy(revision = 85), true)
        assertTrue(restarted.lockStateFlow.first().effectiveLocked)
        assertNotNull(directBootSecureLockState(marker.state))
    }

    @Test fun revokedLeaseMissingVerifierOrDifferentRevisionCannotCommitOrUploadSuccess() = runBlocking {
        val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
        assertFalse(store.overrideLocalLock(identity, 85, authorization, lease()))
        assertFalse(store.overrideLocalLock(identity, 84, authorization.copy(verifier = null), lease()))
        val cancelled = lease().also { it.revoke() }
        assertFalse(store.overrideLocalLock(identity, 84, authorization, cancelled))
        assertTrue(store.lockStateFlow.first().effectiveLocked)
        assertTrue(store.pendingLocalOverrides().isEmpty())
        assertNull(marker.state!!.overrideRevision)
    }

    @Test fun elapsedDeadlineFailsClosedEvenBeforeHandlerCallbackRuns() = runBlocking {
        val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
        var now = 100L
        val lease = LocalOverrideLease(200L, { now }, { true })
        now = 200L
        assertFalse(store.overrideLocalLock(identity, 84, authorization, lease))
        assertTrue(store.lockStateFlow.first().effectiveLocked)
        assertTrue(store.pendingLocalOverrides().isEmpty())
    }

    @Test fun liveContainmentLossRejectsCommitBeforeExplicitRevocationCallback() = runBlocking {
        val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
        var contained = true
        val lease = LocalOverrideLease(Long.MAX_VALUE, { 0L }, { contained })
        contained = false
        assertFalse(store.overrideLocalLock(identity, 84, authorization, lease))
        assertTrue(store.lockStateFlow.first().effectiveLocked)
        assertTrue(store.pendingLocalOverrides().isEmpty())
    }

    @Test fun interruptedAuditFailsClosedAndInterruptedFinalWriteRecoversBoundSuccess() = runBlocking {
        for (stage in listOf(1, 2)) {
            val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
            memory.failAt = memory.edits + stage
            assertTrue(runCatching { store.overrideLocalLock(identity, 84, authorization, lease()) }.isFailure)
            val restarted = DeviceStore(memory, secureLockMarker = marker)
            assertEquals(stage == 1, restarted.lockStateFlow.first().effectiveLocked)
            assertEquals(if (stage == 1) 0 else 1, restarted.pendingLocalOverrides().size)
        }
    }

    @Test fun unenrollmentAndReenrollmentInvalidateOverrideVerifierAndAudit() = runBlocking {
        for (action in listOf("authoritative", "reenroll", "generation", "cleanup")) {
            val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
            assertTrue(store.overrideLocalLock(identity, 84, authorization, lease()))
            when (action) {
                "authoritative" -> { store.clearLockForAuthoritativeUnenrollment(); store.clear() }
                "reenroll" -> store.saveDeviceData("different-token", "generation-b")
                "generation" -> store.saveDeviceData(identity.token, "generation-b")
                "cleanup" -> store.clear()
            }
            assertNull(store.localLockAuthorization())
            assertNull(marker.state?.overrideRevision)
            assertTrue(store.pendingLocalOverrides().isEmpty())
            assertFalse(store.overrideLocalLock(identity, 84, authorization, lease()))
        }
    }

    @Test fun authoritativeRemovalDisablesFutureUseAndDelayedSnapshotCannotReauthorize() = runBlocking {
        val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
        val removed = authorization.copy(version = 5, verifier = null)
        assertTrue(store.syncLocalLockAuthorization(identity, removed))
        assertFalse(store.syncLocalLockAuthorization(identity, authorization))
        assertNull(store.localLockAuthorization()!!.verifier)
        assertFalse(store.overrideLocalLock(identity, 84, authorization, lease()))
        assertTrue(store.lockStateFlow.first().effectiveLocked)
        assertFalse(store.syncLocalLockAuthorization(identity.copy(generation = "other"), authorization))
    }

    @Test fun auditAcknowledgementIsDurableAndDoesNotChangeLockIntent() = runBlocking {
        val memory = Memory(); val marker = Marker(); val store = prepare(memory, marker)
        assertTrue(store.overrideLocalLock(identity, 84, authorization, lease()))
        val event = store.pendingLocalOverrides().single()
        assertEquals(84L, event.lock_revision)
        assertEquals(identity.generation, event.enrollment_generation)
        assertEquals(key.credential_reference, event.credential_reference)
        store.acknowledgeLocalOverrides(listOf(event.client_event_id))
        assertTrue(DeviceStore(memory, secureLockMarker = marker).pendingLocalOverrides().isEmpty())
        assertFalse(store.lockStateFlow.first().effectiveLocked)
        assertEquals("indefinite", store.lockStateFlow.first().lockedUntil)
    }
}
