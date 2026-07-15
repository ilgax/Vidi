package com.vidi.android.ui.screens

import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertThrows
import org.junit.Test

class EnrollmentVpnPolicyTest {
    @Test
    fun persistsIdentityBeforeStartingVpn() = runBlocking {
        val steps = mutableListOf<String>()

        val startError = persistIdentityThenStartVpn(
            deviceId = "signed-device-token",
            persistIdentity = { steps += "persist" },
            startVpn = { steps += "start" },
        )

        assertEquals(listOf("persist", "start"), steps)
        assertEquals(null, startError)
    }

    @Test
    fun serviceStartFailureKeepsPersistedEnrollmentAndReturnsError() = runBlocking {
        var persisted = false
        val failure = IllegalStateException("service unavailable")

        val startError = persistIdentityThenStartVpn(
            deviceId = "signed-device-token",
            persistIdentity = { persisted = true },
            startVpn = { throw failure },
        )

        assertEquals(true, persisted)
        assertEquals(failure, startError)
    }

    @Test
    fun persistenceFailureLeavesVpnStopped() {
        var started = false

        assertThrows(IllegalStateException::class.java) {
            runBlocking {
                persistIdentityThenStartVpn(
                    deviceId = "signed-device-token",
                    persistIdentity = { throw IllegalStateException("write failed") },
                    startVpn = { started = true },
                )
            }
        }

        assertFalse(started)
    }

    @Test
    fun blankIdentityLeavesVpnStopped() {
        var persisted = false
        var started = false

        assertThrows(IllegalArgumentException::class.java) {
            runBlocking {
                persistIdentityThenStartVpn(
                    deviceId = " ",
                    persistIdentity = { persisted = true },
                    startVpn = { started = true },
                )
            }
        }

        assertFalse(persisted)
        assertFalse(started)
    }
}
