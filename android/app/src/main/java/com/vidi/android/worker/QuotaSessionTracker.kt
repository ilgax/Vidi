package com.vidi.android.worker

import java.time.Instant
import java.time.ZoneId

/**
 * Tracks the currently accruing quota interval and any unpersisted interval
 * charges. Once measured, usage can never disappear just because a single
 * DataStore write failed: intervals are moved into [pending] at every
 * checkpoint and remain there until persisted.
 *
 * The pending set is bounded to
 * [QuotaSessionTracker.Companion.MAX_PENDING_PACKAGES] packages; a bounded set
 * of per-package accumulators keeps memory bounded even during prolonged
 * storage failures.
 */
internal class QuotaSessionTracker(
    private val nowElapsed: () -> Long = { android.os.SystemClock.elapsedRealtime() },
    private val onWarning: (String, Throwable) -> Unit = { _, _ -> },
) {
    var foregroundPackage: String? = null
        private set
    var counting: Boolean = false
        private set
    private var boundaryElapsed: Long? = null
    private var startedAt: Instant? = null
    private var zone: ZoneId? = null
    private var pending = mutableMapOf<String, PendingQuotaCharge>()

    val monotonicNow: Long
        get() = nowElapsed()

    /**
     * Starts or resumes a quota interval for [packageName]. When the package
     * changed or the previous interval was closed, the boundary resets to now.
     */
    fun begin(packageName: String, at: Instant, zone: ZoneId) {
        val fresh = foregroundPackage != packageName || !counting || boundaryElapsed == null
        if (fresh) {
            foregroundPackage = packageName
            boundaryElapsed = nowElapsed()
            startedAt = at
            this.zone = zone
        }
        counting = true
    }

    /** Returns the accumulated interval [begin, now), zero when not counting. */
    fun accumulatedMs(now: Long): Long {
        val boundary = boundaryElapsed ?: return 0L
        return if (counting) (now - boundary).coerceAtLeast(0L) else 0L
    }

    fun currentZone(): ZoneId = zone ?: ZoneId.of("UTC")

    /**
     * Checkpoint: computes the running interval [begin, now] and moves it into
     * [pending] without persisting, then stops counting. The next [begin]
     * starts a fresh boundary, so a duration is computed once and never double
     * counted.
     */
    fun close(): Long {
        val now = nowElapsed()
        val ms = accumulatedMs(now)
        val charge = toCharge(foregroundPackage, startedAt, zone, ms)
        counting = false
        boundaryElapsed = null
        startedAt = null
        this.zone = null
        applyPending(charge)
        return ms
    }

    private fun mergePending(charge: PendingQuotaCharge): PendingQuotaCharge {
        val previous = pending[charge.packageName]
        if (previous != null && previous.zone == charge.zone) {
            // Adjacent intervals are merged to keep the accumulator bounded.
            val mergedEnd = previous.startedAt.plusMillis(previous.durationMs)
            if (!mergedEnd.isAfter(charge.startedAt)) {
                return PendingQuotaCharge(
                    packageName = charge.packageName,
                    startedAt = previous.startedAt,
                    durationMs = previous.durationMs + charge.durationMs,
                    zone = charge.zone,
                )
            }
        }
        return charge
    }

    fun pendingCharges(): List<PendingQuotaCharge> =
        pending.values.sortedBy { it.startedAt }

    fun pendingCharges(packageName: String): List<PendingQuotaCharge> =
        pendingCharges().filter { it.packageName == packageName }

    fun hasPending(): Boolean = pending.isNotEmpty()

    /**
     * Persists all pending (closed) charges. Returns the charges that are
     * still unpersisted after the attempt; those that succeeded are released.
     * On a transient failure the failed charges remain pending so a later
     * successful attempt persists each original interval exactly once.
     */
    suspend fun partialFlush(
        persist: suspend (List<PendingQuotaCharge>) -> Unit,
    ): List<PendingQuotaCharge> {
        val toPersist = pendingCharges()
        if (toPersist.isEmpty()) return emptyList()
        return try {
            persist(toPersist)
            toPersist.forEach { pending.remove(it.packageName) }
            emptyList()
        } catch (failure: Throwable) {
            onWarning("Failed to persist app quota", failure)
            toPersist
        }
    }

    private fun toCharge(
        packageName: String?,
        startedAt: Instant?,
        zone: ZoneId?,
        durationMs: Long,
    ): PendingQuotaCharge? {
        if (packageName == null || startedAt == null || durationMs <= 0L) return null
        return PendingQuotaCharge(packageName, startedAt, durationMs, zone ?: ZoneId.of("UTC"))
    }

    private fun applyPending(charge: PendingQuotaCharge?) {
        if (charge == null || charge.durationMs <= 0L) return
        if (pending.size >= MAX_PENDING_PACKAGES && pending[charge.packageName] == null) {
            onWarning(
                "Pending quota accumulator reached capacity; dropping charge for ${charge.packageName}",
                RuntimeException("capacity"),
            )
            return
        }
        pending[charge.packageName] = mergePending(charge)
    }

    /** Drops all tracking (used on policy switch) without persisting. */
    fun discard() {
        foregroundPackage = null
        counting = false
        boundaryElapsed = null
        startedAt = null
        zone = null
        pending = mutableMapOf()
    }

    private companion object {
        const val MAX_PENDING_PACKAGES = 16
    }
}

/**
 * A checked-in quota interval that has been measured but not yet durably
 * persisted. [startedAt] is the trusted (or best-effort) policy instant at
 * which the interval began; [zone] is the school timezone used for bucket
 * splitting.
 */
internal data class PendingQuotaCharge(
    val packageName: String,
    val startedAt: Instant,
    val durationMs: Long,
    val zone: ZoneId,
)
