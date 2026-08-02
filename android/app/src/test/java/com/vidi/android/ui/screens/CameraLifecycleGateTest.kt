package com.vidi.android.ui.screens

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class CameraLifecycleGateTest {
    @Test
    fun disposalReleasesCameraResourcesExactlyOnce() {
        val releases = mutableListOf<String>()
        val gate = CameraLifecycleGate()

        gate.disposeOnce {
            releases += "analysis"
            releases += "provider"
            releases += "scanner"
            releases += "executor"
        }
        gate.disposeOnce { releases += "unexpected" }

        assertEquals(listOf("analysis", "provider", "scanner", "executor"), releases)
        assertFalse(gate.isActive())
    }

    @Test
    fun providerCompletionAfterDisposalCannotBind() {
        val gate = CameraLifecycleGate()
        var bindCount = 0

        gate.disposeOnce { }

        assertFalse(gate.runIfActive { bindCount++ })
        assertEquals(0, bindCount)
    }

    @Test
    fun activeProviderCompletionCanBindBeforeDisposal() {
        val gate = CameraLifecycleGate()
        var bindCount = 0

        assertTrue(gate.runIfActive { bindCount++ })
        assertEquals(1, bindCount)
    }
}
