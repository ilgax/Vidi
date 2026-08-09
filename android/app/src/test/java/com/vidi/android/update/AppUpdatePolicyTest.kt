package com.vidi.android.update

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AppUpdatePolicyTest {
    @Test
    fun currentVersionAtLatestDoesNotPrompt() {
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1026, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionAboveLatestDoesNotPrompt() {
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1027, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionBetweenMinimumAndLatestUsesFlexibleUpdate() {
        assertEquals(
            UpdateRequirement.FLEXIBLE,
            decideUpdateRequirement(1025, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionBelowMinimumUsesImmediateUpdate() {
        assertEquals(
            UpdateRequirement.IMMEDIATE,
            decideUpdateRequirement(1024, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionEqualToMinimumIsFlexibleWhenLatestIsHigher() {
        assertEquals(
            UpdateRequirement.FLEXIBLE,
            decideUpdateRequirement(1025, latestVersionCode = 1027, minimumVersionCode = 1025),
        )
    }

    @Test
    fun equalMinimumAndLatestIsDeterministic() {
        assertEquals(
            UpdateRequirement.IMMEDIATE,
            decideUpdateRequirement(1024, latestVersionCode = 1025, minimumVersionCode = 1025),
        )
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1025, latestVersionCode = 1025, minimumVersionCode = 1025),
        )
    }

    @Test
    fun invalidServerPolicyIsSafeNoOp() {
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1, latestVersionCode = 10, minimumVersionCode = 11),
        )
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1, latestVersionCode = -1, minimumVersionCode = 0),
        )
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1, latestVersionCode = null, minimumVersionCode = null),
        )
        assertFalse(AppUpdatePolicy(10, 11).isValid())
        assertTrue(AppUpdatePolicy(10, 10).isValid())
    }
}
