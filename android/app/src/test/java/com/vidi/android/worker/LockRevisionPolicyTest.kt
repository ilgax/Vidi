package com.vidi.android.worker

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class LockRevisionPolicyTest {
    @Test
    fun firebaseAppliesOnlyNewerRevision() {
        assertTrue(LockRevisionPolicy.shouldApplyFirebase(incoming = 8, current = 7))
        assertFalse(LockRevisionPolicy.shouldApplyFirebase(incoming = 7, current = 7))
        assertFalse(LockRevisionPolicy.shouldApplyFirebase(incoming = 6, current = 7))
    }

    @Test
    fun authoritativeHeartbeatReappliesEqualButRejectsOlderRevision() {
        assertTrue(LockRevisionPolicy.shouldApplyAuthoritative(incoming = 8, current = 8))
        assertTrue(LockRevisionPolicy.shouldApplyAuthoritative(incoming = 9, current = 8))
        assertFalse(LockRevisionPolicy.shouldApplyAuthoritative(incoming = 7, current = 8))
    }
}
