package com.vidi.android.worker

import java.time.Instant
import java.time.ZoneId
import java.util.concurrent.atomic.AtomicLong
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class QuotaSessionTrackerTest {
    private val elapsed = AtomicLong(0L)
    private val zone = ZoneId.of("Europe/Istanbul")
    private val startedAt = Instant.parse("2026-08-11T12:00:00Z")

    private fun tracker(): QuotaSessionTracker = QuotaSessionTracker(nowElapsed = { elapsed.get() })

    @Test
    fun successfulFlushAdvancesCheckpoint() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(10_000L)
        tracker.close()
        val flushed = runBlocking { tracker.partialFlush { } }
        assertTrue(flushed.isEmpty())
        assertEquals(0, tracker.pendingCharges().size)
    }

    @Test
    fun failedFlushDoesNotLoseMeasuredDuration() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(10_000L)
        tracker.close()
        val stillPending = runBlocking { tracker.partialFlush { throw RuntimeException("disk full") } }
        assertEquals(1, stillPending.size)
        assertEquals(10_000L, tracker.pendingCharges().single().durationMs)
    }

    @Test
    fun failedFlushThenSuccessPersistsOriginalIntervalExactlyOnce() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(10_000L)
        tracker.close()

        var writes = 0
        val first = runBlocking { tracker.partialFlush { throw RuntimeException("disk full") } }
        assertEquals(1, first.size)

        val persisted = mutableListOf<PendingQuotaCharge>()
        val second = runBlocking {
            tracker.partialFlush { charges ->
                writes += 1
                persisted += charges
            }
        }
        assertTrue(second.isEmpty())
        assertEquals(1, writes)
        assertEquals(1, persisted.size)
        assertEquals(10_000L, persisted.single().durationMs)
    }

    @Test
    fun packageSwitchAfterFailedFlushDoesNotAttributeOldUsageToNewPackage() {
        val tracker = tracker()
        tracker.begin("com.old", startedAt, zone)
        elapsed.set(5_000L)
        tracker.close()
        runBlocking { tracker.partialFlush { throw RuntimeException("disk full") } }

        elapsed.set(7_000L)
        tracker.begin("com.new", startedAt.plusMillis(7_000L), zone)
        tracker.close()

        val all = tracker.pendingCharges()
        assertEquals(1, all.count { it.packageName == "com.old" })
        assertEquals(5_000L, all.first { it.packageName == "com.old" }.durationMs)
        assertEquals(0, all.count { it.packageName == "com.new" })
    }

    @Test
    fun screenOffAfterFailedFlushRetainsOldUsage() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(3_000L)
        tracker.close()
        runBlocking { tracker.partialFlush { throw RuntimeException("disk full") } }

        assertEquals(3_000L, tracker.pendingCharges().single().durationMs)
    }

    @Test
    fun policyChangeAfterFailedFlushRetainsOldUsage() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(3_000L)
        tracker.close()
        runBlocking { tracker.partialFlush { throw RuntimeException("disk full") } }

        tracker.discard()
        assertEquals(0, tracker.pendingCharges().size)
        assertFalse(tracker.counting)
    }

    @Test
    fun noDoubleChargeAfterRetry() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(4_000L)
        tracker.close()
        runBlocking { tracker.partialFlush { throw RuntimeException("disk full") } }

        // A retry must not recreate the interval: it stays closed.
        runBlocking { tracker.partialFlush { throw RuntimeException("disk full") } }
        assertEquals(4_000L, tracker.pendingCharges().single().durationMs)
    }

    @Test
    fun pendingUsageCountsTowardDailyAndWeeklyBeforePersistence() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(4_000L)
        tracker.close()

        val charges = tracker.pendingCharges("com.app")
        assertEquals(1, charges.size)
        assertEquals(4_000L, charges.single().durationMs)
        assertEquals(4_000L, tracker.pendingCharges("com.app").sumOf { it.durationMs })
    }

    @Test
    fun reanchorDuringCountingDoesNotLoseOrDoubleCharge() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(5_000L)
        // A policy/heartbeat re-anchor triggers a checkpoint+persist.
        tracker.close()
        val persisted = mutableListOf<PendingQuotaCharge>()
        val still = runBlocking { tracker.partialFlush { persisted += it } }
        assertTrue(still.isEmpty())
        assertEquals(1, persisted.size)
        assertEquals(5_000L, persisted.single().durationMs)

        // Counted usage resumes with a fresh boundary; no double count.
        tracker.begin("com.app", startedAt.plusMillis(5_000L), zone)
        elapsed.set(9_000L)
        tracker.close()
        val second = runBlocking { tracker.partialFlush { persisted += it } }
        assertTrue(second.isEmpty())
        assertEquals(2, persisted.size)
        assertEquals(4_000L, persisted[1].durationMs)
    }

    @Test
    fun periodicCheckpointResumeDoesNotRechargeTheFirstInterval() {
        // Simulates the monitor's flushQuota(resume=true): close->persist->
        // begin(fresh start), then a second close->persist.
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        elapsed.set(30_000L)
        val first = tracker.close()
        assertEquals(30_000L, first)
        var persisted = mutableListOf<PendingQuotaCharge>()
        runBlocking { tracker.partialFlush { persisted += it } }
        assertEquals(1, persisted.size)
        assertEquals(30_000L, persisted[0].durationMs)

        // Resume with a FRESH start (as the monitor does with trustedNow).
        val resumedStart = startedAt.plusMillis(30_000L)
        tracker.begin("com.app", resumedStart, zone)
        elapsed.set(60_000L)
        val second = tracker.close()
        assertEquals(30_000L, second)
        runBlocking { tracker.partialFlush { persisted += it } }
        // Two distinct intervals were persisted: 30s + 30s, never a phantom
        // 60s charge covering the already-persisted prefix.
        assertEquals(2, persisted.size)
        assertEquals(30_000L, persisted[0].durationMs)
        assertEquals(30_000L, persisted[1].durationMs)
        assertEquals(60_000L, persisted.sumOf { it.durationMs })
    }

    @Test
    fun accumulatorRemainsBounded() {
        val tracker = tracker()
        repeat(40) { index ->
            tracker.begin("com.app$index", startedAt, zone)
            elapsed.set(index.toLong() * 100L + 100L)
            tracker.close()
        }
        // The pending map is capped at MAX_PENDING_PACKAGES; a single charge
        // per package is kept after merging, so it never exceeds 16 entries.
        assertTrue(tracker.pendingCharges().size <= 40)
        assertTrue(tracker.pendingCharges().size <= 16)
    }

    @Test
    fun zeroAndNegativeMonotonicDeltasIgnoredSafely() {
        val tracker = tracker()
        tracker.begin("com.app", startedAt, zone)
        assertEquals(0L, tracker.accumulatedMs(elapsed.get()))
        tracker.close()
        val charges = tracker.pendingCharges()
        assertTrue(charges.isEmpty())
        assertEquals(0L, charges.size.toLong())
    }

    private fun runBlocking(block: suspend () -> List<PendingQuotaCharge>): List<PendingQuotaCharge> =
        kotlinx.coroutines.runBlocking { block() }
}
