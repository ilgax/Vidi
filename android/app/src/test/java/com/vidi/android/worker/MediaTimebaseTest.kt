package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class MediaTimebaseTest {
    private val wall0 = 1_700_000_000_000L
    private val elapsed0 = 5_000L

    @Test
    fun `normal timeline projects wall directly`() {
        val timebase = MediaTimebase()
        assertEquals(wall0, timebase.project(elapsed0, wall0))
        assertEquals(wall0 + 60_000, timebase.project(elapsed0 + 60_000, wall0 + 60_000))
    }

    @Test
    fun `forward wall correction is followed and creates a gap not an overlap`() {
        val timebase = MediaTimebase()
        val firstEnd = timebase.project(elapsed0 + 600_000, wall0 + 600_000)

        // Wall clock jumps forward five minutes at the same elapsed instant.
        val secondStart = timebase.project(elapsed0 + 600_000, wall0 + 900_000)

        assertTrue(secondStart >= firstEnd)
        assertEquals(300_000L, secondStart - firstEnd)
    }

    @Test
    fun `backward wall correction cannot move the timeline backward`() {
        val timebase = MediaTimebase()
        val firstEnd = timebase.project(elapsed0 + 600_000, wall0 + 600_000)

        // Wall clock corrected backward five minutes.
        val secondStart = timebase.project(elapsed0 + 600_000, wall0 + 300_000)

        assertEquals(firstEnd, secondStart)
        // The projection resumes at the same pace as elapsed time.
        assertEquals(firstEnd + 60_000, timebase.project(elapsed0 + 660_000, wall0 + 360_000))
    }

    @Test
    fun `concurrent timestamps share one projection across a correction`() {
        val timebase = MediaTimebase()
        val sessionAStart = timebase.project(elapsed0, wall0)
        val wallCorrection = -300_000L
        val sessionBStart = timebase.project(elapsed0 + 60_000, wall0 + 60_000 + wallCorrection)

        assertEquals(sessionAStart + 60_000, sessionBStart)
        assertEquals(60_000L, sessionBStart - sessionAStart)
    }

    @Test
    fun `elapsed reset after reboot re-anchors safely`() {
        val timebase = MediaTimebase()
        val last = timebase.project(elapsed0 + 3_600_000, wall0 + 3_600_000)

        // Reboot: elapsedRealtime resets while the wall clock advanced.
        val afterReboot = timebase.project(1_000, last + 120_000)
        assertEquals(last + 120_000, afterReboot)
        assertTrue(afterReboot >= last)
    }

    @Test
    fun `persisted timebase state continues the projection after process death`() {
        val first = MediaTimebase()
        first.project(elapsed0, wall0)
        first.project(elapsed0 + 600_000, wall0 + 600_000)
        val state = first.state()
        assertEquals(MediaTimebaseState(wall0, elapsed0, wall0 + 600_000), state)

        val restored = MediaTimebase(state)
        val resumed = restored.project(elapsed0 + 600_000, wall0 + 300_000)
        assertEquals(wall0 + 600_000, resumed)
        assertEquals(wall0 + 660_000, restored.project(elapsed0 + 660_000, wall0 + 360_000))
    }
}