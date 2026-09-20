package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class MediaCheckpointCadenceTest {
    @Test
    fun `idle collector never starts a checkpoint cadence`() {
        val cadence = MediaCheckpointCadence()

        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("a", false))
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("b", false))
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionRemoved("c"))
        assertFalse(cadence.isActive)
    }

    @Test
    fun `first playback starts exactly one cadence`() {
        val cadence = MediaCheckpointCadence()

        assertEquals(MediaCheckpointCadenceAction.START, cadence.onSessionPlaying("a", true))
        assertTrue(cadence.isActive)
        // Additional simultaneous sessions reuse the single cadence and a
        // duplicate callback cannot start another loop.
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("b", true))
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("c", true))
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("a", true))
        assertTrue(cadence.isActive)
    }

    @Test
    fun `last playback stopping stops the cadence exactly once`() {
        val cadence = MediaCheckpointCadence()
        cadence.onSessionPlaying("a", true)
        cadence.onSessionPlaying("b", true)

        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("a", false))
        assertTrue(cadence.isActive)
        assertEquals(MediaCheckpointCadenceAction.STOP, cadence.onSessionPlaying("b", false))
        assertFalse(cadence.isActive)
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("b", false))
        assertFalse(cadence.isActive)
    }

    @Test
    fun `playback after idle starts the cadence again`() {
        val cadence = MediaCheckpointCadence()
        cadence.onSessionPlaying("a", true)
        cadence.onSessionPlaying("a", false)

        assertEquals(MediaCheckpointCadenceAction.START, cadence.onSessionPlaying("a", true))
        assertTrue(cadence.isActive)
    }

    @Test
    fun `removing the last playing session stops the cadence`() {
        val cadence = MediaCheckpointCadence()
        cadence.onSessionPlaying("a", true)

        assertEquals(MediaCheckpointCadenceAction.STOP, cadence.onSessionRemoved("a"))
        assertFalse(cadence.isActive)
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionRemoved("a"))
    }

    @Test
    fun `reset stops an active cadence`() {
        val cadence = MediaCheckpointCadence()
        cadence.onSessionPlaying("a", true)

        assertEquals(MediaCheckpointCadenceAction.STOP, cadence.reset())
        assertFalse(cadence.isActive)
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.reset())
        assertFalse(cadence.isActive)
    }

    @Test
    fun `unenrollment stops an active cadence immediately`() {
        val cadence = MediaCheckpointCadence()
        cadence.onSessionPlaying("a", true)

        assertEquals(MediaCheckpointCadenceAction.STOP, cadence.onEnrollmentChanged(false))
        assertFalse(cadence.isActive)
    }

    @Test
    fun `playback transitions while unenrolled never restart the cadence`() {
        val cadence = MediaCheckpointCadence()
        cadence.onEnrollmentChanged(false)

        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("a", true))
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("b", true))
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("a", false))
        assertFalse(cadence.isActive)
    }

    @Test
    fun `listener starting unenrolled with an active session starts no cadence`() {
        val cadence = MediaCheckpointCadence(initiallyEnrolled = false)

        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onSessionPlaying("a", true))
        assertFalse(cadence.isActive)
    }

    @Test
    fun `fresh enrollment with an already playing session starts one cadence`() {
        val cadence = MediaCheckpointCadence(initiallyEnrolled = false)
        cadence.onSessionPlaying("a", true)

        assertEquals(MediaCheckpointCadenceAction.START, cadence.onEnrollmentChanged(true))
        assertTrue(cadence.isActive)
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.onEnrollmentChanged(true))
    }

    @Test
    fun `syncPlayingSessions starts once for multiple sessions`() {
        val cadence = MediaCheckpointCadence()

        assertEquals(
            MediaCheckpointCadenceAction.START,
            cadence.syncPlayingSessions(listOf("a", "b", "c")),
        )
        assertTrue(cadence.isActive)
        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.syncPlayingSessions(listOf("a", "b", "c")))
        assertEquals(MediaCheckpointCadenceAction.STOP, cadence.syncPlayingSessions(emptyList()))
        assertFalse(cadence.isActive)
    }

    @Test
    fun `sync while unenrolled stays stopped until enrollment`() {
        val cadence = MediaCheckpointCadence(initiallyEnrolled = false)

        assertEquals(MediaCheckpointCadenceAction.NONE, cadence.syncPlayingSessions(listOf("a", "b")))
        assertFalse(cadence.isActive)
        assertEquals(MediaCheckpointCadenceAction.START, cadence.onEnrollmentChanged(true))
        assertTrue(cadence.isActive)
    }

    @Test
    fun `idle state transitions never produce a start`() {
        val cadence = MediaCheckpointCadence()
        val actions = mutableListOf<MediaCheckpointCadenceAction>()
        actions += cadence.onSessionPlaying("a", false)
        actions += cadence.onSessionRemoved("a")
        actions += cadence.onSessionPlaying("b", false)
        actions += cadence.reset()

        assertEquals(List(actions.size) { MediaCheckpointCadenceAction.NONE }, actions)
        assertFalse(cadence.isActive)
    }
}