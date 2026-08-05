package com.vidi.android.ui

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DevPortalPatternPolicyTest {
    @Test
    fun repeatedEdgesArePreserved() {
        val path = listOf(0, 1, 0, 1, 0)

        assertTrue(DevPortalPatternPolicy.isValid(path))
        assertEquals("0-1-0-1-0", DevPortalPatternPolicy.serialize(path))
    }

    @Test
    fun consecutiveSelfConnectionsAreIgnored() {
        val path = DevPortalPatternPolicy.appendPoint(
            DevPortalPatternPolicy.appendPoint(listOf(0), 0),
            1,
        )

        assertEquals(listOf(0, 1), path)
    }

    @Test
    fun invalidPathsAreRejected() {
        assertFalse(DevPortalPatternPolicy.isValid(listOf(0, 1, 2, 3)))
        assertFalse(DevPortalPatternPolicy.isValid(listOf(0, 1, 1, 2, 3)))
        assertFalse(DevPortalPatternPolicy.isValid(listOf(0, 1, 2, 3, 16)))
    }

    @Test
    fun pathCannotGrowPastTheMaximum() {
        val path = (0 until DevPortalPatternPolicy.MAX_POINTS)
            .map { it % DevPortalPatternPolicy.POINT_COUNT }
        val extended = DevPortalPatternPolicy.appendPoint(path, 0)

        assertEquals(path, extended)
        assertTrue(DevPortalPatternPolicy.isValid(path))
    }
}
