package com.vidi.android.worker

import com.vidi.android.StartupLockAction
import com.vidi.android.data.local.StoredLockState
import com.vidi.android.startupLockAction
import java.time.ZonedDateTime
import org.junit.Assert.assertEquals
import org.junit.Test

class BootCompletedReceiverTest {
    @Test
    fun unenrolledDeviceDoesNothing() {
        assertEquals(
            BootRecoveryAction.NOOP,
            bootRecoveryAction(enrolled = false, vpnConsentGranted = false),
        )
    }

    @Test
    fun enrolledDeviceWithoutConsentGetsRepairPath() {
        assertEquals(
            BootRecoveryAction.REPAIR_VPN_CONSENT,
            bootRecoveryAction(enrolled = true, vpnConsentGranted = false),
        )
    }

    @Test
    fun enrolledConsentedDeviceStartsMonitoring() {
        assertEquals(
            BootRecoveryAction.START_MONITORING,
            bootRecoveryAction(enrolled = true, vpnConsentGranted = true),
        )
    }

    @Test
    fun intentionallyStoppedMonitoringDoesNotStartAtBoot() {
        assertEquals(
            BootRecoveryAction.NOOP,
            bootRecoveryAction(
                enrolled = true,
                vpnConsentGranted = true,
                monitoringExpected = false,
            ),
        )
    }

    @Test
    fun bootLockRecoveryUsesSharedSnapshotPolicy() {
        val now = ZonedDateTime.parse("2026-08-02T12:00:00Z")

        assertEquals(
            StartupLockAction.SHOW,
            startupLockAction(
                StoredLockState(revision = 11L, lockedUntil = "indefinite"),
                now,
            ),
        )
        assertEquals(
            StartupLockAction.CLEAR,
            startupLockAction(
                StoredLockState(revision = 12L, lockedUntil = "not-a-timestamp"),
                now,
            ),
        )
    }
}
