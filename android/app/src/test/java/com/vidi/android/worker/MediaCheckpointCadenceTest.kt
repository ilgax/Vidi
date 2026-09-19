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