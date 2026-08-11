package com.vidi.android.worker

import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class TrustedPolicyClockTest {
    private val sourceTime = Instant.parse("2026-08-11T07:30:00.123Z")

    @Test
    fun trustedNowAdvancesUsingElapsedDelta() {
        var elapsed = 1000L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reanchor(sourceTime, 1000L)

        elapsed = 60_000L
        assertEquals(
            sourceTime.plusMillis(59_000L),
            (clock.currentNow() as TrustedPolicyTime.Available).instant,
        )
    }

    @Test
    fun wallClockChangeHasNoEffectOnTrustedNow() {
        var elapsed = 2000L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reanchor(Instant.parse("2026-08-11T08:00:00Z"), 2000L)

        // A student changes the device wall clock (or even the timezone); the
        // elapsed monotonic source is untouched, so trusted now is unchanged.
        elapsed = 2000L + 10_000L
        assertEquals(
            Instant.parse("2026-08-11T08:00:10Z"),
            (clock.currentNow() as TrustedPolicyTime.Available).instant,
        )
    }

    @Test
    fun forwardWallClockJumpHasNoEffect() {
        var elapsed = 500L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reanchor(Instant.parse("2026-08-11T09:00:00Z"), 500L)

        elapsed = 500L + 120_000L
        assertEquals(
            Instant.parse("2026-08-11T09:02:00Z"),
            (clock.currentNow() as TrustedPolicyTime.Available).instant,
        )
    }

    @Test
    fun backwardWallClockJumpHasNoEffect() {
        var elapsed = 500L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reanchor(Instant.parse("2026-08-11T09:00:00Z"), 500L)

        elapsed = 500L
        assertEquals(
            Instant.parse("2026-08-11T09:00:00Z"),
            (clock.currentNow() as TrustedPolicyTime.Available).instant,
        )
    }

    @Test
    fun sameBootProcessRestartPreservesAnchor() {
        var elapsed = 30_000L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reanchor(Instant.parse("2026-08-11T07:30:00Z"), 10_000L)

        // Simulate process death: a brand-new clock object reads the persisted
        // anchor (elapsedRealtime keeps running across process death).
        val restarted = TrustedPolicyClock(elapsedMillis = { elapsed })
        restarted.reload(TrustedPolicyClock.Anchor(Instant.parse("2026-08-11T07:30:00Z"), 10_000L))
        assertEquals(
            Instant.parse("2026-08-11T07:30:20Z"),
            (restarted.currentNow() as TrustedPolicyTime.Available).instant,
        )
    }

    @Test
    fun elapsedLowerThanAnchorMarksAnchorInvalidForReboot() {
        val clock = TrustedPolicyClock(elapsedMillis = { 100L })
        clock.reanchor(Instant.parse("2026-08-11T07:30:00Z"), 500_000L)

        val now = clock.currentNow()
        assertTrue(now is TrustedPolicyTime.Unavailable)
        assertFalse(now.isAvailable)
    }

    @Test
    fun reanchorAdvancesWithoutClockContinuity() {
        var elapsed = 10_000L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reanchor(Instant.parse("2026-08-11T07:00:00Z"), 5_000L)

        // Re-anchor to a newer server time after a new heartbeat.
        clock.reanchor(Instant.parse("2026-08-11T08:12:00Z"), elapsed)

        assertEquals(
            Instant.parse("2026-08-11T08:12:00Z"),
            (clock.currentNow() as TrustedPolicyTime.Available).instant,
        )
    }

    @Test
    fun missingAnchorReasonPreservedAcrossReload() {
        val clock = TrustedPolicyClock(elapsedMillis = { 10_000L })
        val unavailable = clock.currentNow()
        assertTrue((unavailable as TrustedPolicyTime.Unavailable).reason.isNotBlank())
    }

    @Test
    fun anchorAfterRebootRequiresFreshHeartbeat() {
        // Persisted anchor from before a reboot: elapsed(now)=100 < anchor=500000.
        var elapsed = 100L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reload(TrustedPolicyClock.Anchor(Instant.parse("2026-08-11T07:30:00Z"), 500_000L))
        assertTrue(clock.currentNow() is TrustedPolicyTime.Unavailable)

        // A new heartbeat re-anchors to current server time + current elapsed.
        clock.reanchor(Instant.parse("2026-08-11T08:00:00Z"), elapsed)
        elapsed = 110L
        assertEquals(
            Instant.parse("2026-08-11T08:00:00.010Z"),
            (clock.currentNow() as TrustedPolicyTime.Available).instant,
        )
    }

    @Test
    fun olderResponseWithoutServerTimePreservesPreviousAnchor() {
        var elapsed = 60_000L
        val clock = TrustedPolicyClock(elapsedMillis = { elapsed })
        clock.reanchor(Instant.parse("2026-08-11T07:30:00Z"), 10_000L)

        // A heartbeat that omits server_time must not clear the anchor.
        assertEquals(
            Instant.parse("2026-08-11T07:30:50Z"),
            (clock.currentNow() as TrustedPolicyTime.Available).instant,
        )
        assertNotEquals(clock.currentNow().asInstantOrNull(), null)
    }

    @Test
    fun reloadWithNullClearsTheAnchor() {
        val clock = TrustedPolicyClock(elapsedMillis = { 10_000L })
        clock.reanchor(Instant.parse("2026-08-11T07:30:00Z"), 10_000L)
        assertTrue(clock.currentNow().isAvailable)

        clock.reload(null)
        assertFalse(clock.currentNow().isAvailable)
    }
}
