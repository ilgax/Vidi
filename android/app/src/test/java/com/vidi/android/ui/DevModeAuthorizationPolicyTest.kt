package com.vidi.android.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class DevModeAuthorizationPolicyTest {
    @Test
    fun enablingRequiresNonBlankProof() {
        assertNull(DevModeAuthorizationPolicy.proofForChange(enable = true, proof = null))
        assertNull(DevModeAuthorizationPolicy.proofForChange(enable = true, proof = ""))
        assertEquals("proof-token", DevModeAuthorizationPolicy.proofForChange(true, "proof-token"))
    }

    @Test
    fun disablingNeverSendsProof() {
        assertNull(DevModeAuthorizationPolicy.proofForChange(enable = false, proof = "proof-token"))
    }
}
