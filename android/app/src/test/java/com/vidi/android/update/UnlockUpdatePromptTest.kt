package com.vidi.android.update

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class UnlockUpdatePromptTest {
    private val now = 10L * UNLOCK_UPDATE_PROMPT_INTERVAL_MS

    @Test
    fun promptsOnlyForRequiredUpdatesOutsideALock() {
        assertTrue(shouldPromptUpdateOnUnlock(UpdateRequirement.IMMEDIATE, lockActive = false, lastShownAtMs = 0L, nowMs = now))
        assertFalse(shouldPromptUpdateOnUnlock(UpdateRequirement.FLEXIBLE, lockActive = false, lastShownAtMs = 0L, nowMs = now))
        assertFalse(shouldPromptUpdateOnUnlock(UpdateRequirement.NONE, lockActive = false, lastShownAtMs = 0L, nowMs = now))
        assertFalse(shouldPromptUpdateOnUnlock(UpdateRequirement.IMMEDIATE, lockActive = true, lastShownAtMs = 0L, nowMs = now))
    }

    @Test
    fun promptsAtMostOncePerDay() {
        val shown = now - UNLOCK_UPDATE_PROMPT_INTERVAL_MS + 1
        assertFalse(shouldPromptUpdateOnUnlock(UpdateRequirement.IMMEDIATE, false, shown, now))
        assertTrue(shouldPromptUpdateOnUnlock(UpdateRequirement.IMMEDIATE, false, now - UNLOCK_UPDATE_PROMPT_INTERVAL_MS, now))
        // A clock moved backwards must not suppress the prompt indefinitely.
        assertTrue(shouldPromptUpdateOnUnlock(UpdateRequirement.IMMEDIATE, false, now + 5_000L, now))
    }
}
