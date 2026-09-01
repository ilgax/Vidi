package com.vidi.android.worker

import com.vidi.android.data.api.AppBlockCurfew
import com.vidi.android.data.api.AppBlockPolicy
import java.time.DayOfWeek
import java.time.Instant
import java.time.LocalTime
import java.time.ZoneId
import java.time.temporal.TemporalAdjusters

internal data class AppBlockDecision(
    val blocked: Boolean,
    val reason: String? = null,
)

/**
 * Applies the local developer override only at the final enforcement layer.
 * The policy engine still evaluates the complete downloaded policy normally.
 */
internal object BlockingBypassPolicy {
    fun finalAppBlockDecision(
        decision: AppBlockDecision,
        bypassBlocking: Boolean,
    ): AppBlockDecision = if (bypassBlocking) {
        AppBlockDecision(blocked = false)
    } else {
        decision
    }

    fun shouldSuppressNotification(
        shouldSuppress: Boolean,
        bypassBlocking: Boolean,
    ): Boolean = shouldSuppress && !bypassBlocking
}

internal object AppBlockPolicyEngine {
    fun evaluate(
        policy: AppBlockPolicy,
        packageName: String,
        now: TrustedPolicyTime,
        usage: AppBlockUsage = AppBlockUsage(),
        zone: ZoneId = runCatching { ZoneId.of(policy.school_timezone) }.getOrDefault(ZoneId.of("UTC")),
    ): AppBlockDecision {
        val app = policy.apps.firstOrNull { it.package_name == packageName }
            ?: return AppBlockDecision(blocked = false)

        if (now !is TrustedPolicyTime.Available) {
            return AppBlockDecision(true, "blocked_conservative")
        }

        app.temporary_block_until?.let { expiresAt ->
            if (runCatching { now.instant.isBefore(Instant.parse(expiresAt)) }.getOrDefault(false)) {
                return AppBlockDecision(true, "temporarily_blocked")
            }
        }
        if (app.always_block) return AppBlockDecision(true, "always_blocked")

        app.curfew?.let { curfew ->
            if (isInCurfew(curfew, now.instant, zone)) return AppBlockDecision(true, "curfew")
        }
        app.daily_allowance_ms?.let { limit ->
            if (usage.dailyMs >= limit) return AppBlockDecision(true, "daily_limit")
        }
        app.weekly_allowance_ms?.let { limit ->
            if (usage.weeklyMs >= limit) return AppBlockDecision(true, "weekly_limit")
        }
        return AppBlockDecision(blocked = false)
    }

    internal fun isInCurfew(curfew: AppBlockCurfew, now: Instant, zone: ZoneId): Boolean {
        val local = now.atZone(zone)
        val start = runCatching { LocalTime.parse(curfew.start) }.getOrNull() ?: return false
        val end = runCatching { LocalTime.parse(curfew.end) }.getOrNull() ?: return false
        val days = curfew.days.toSet()
        if (days.isEmpty()) return false
        val currentDay = local.dayOfWeek.value - 1
        if (start == end) return currentDay in days
        if (start < end) {
            return local.toLocalTime() >= start && local.toLocalTime() < end && currentDay in days
        }
        if (local.toLocalTime() >= start && currentDay in days) return true
        if (local.toLocalTime() < end) {
            val previousDay = (currentDay + 6) % 7
            return previousDay in days
        }
        return false
    }

    /**
     * Returns a reason-specific restriction boundary INSTANT when available.
     * These describe only the current restriction; the app may remain blocked
     * by another rule that takes over afterwards, so the UI must present the
     * result as a boundary ("resets at", "ends at") and never as a promise
     * that the app becomes available at that instant.
     *
     * `always_block` and the conservative no-clock state deliberately produce
     * no boundary at all.
     */
    internal fun restrictionBoundary(
        policy: AppBlockPolicy,
        packageName: String,
        decision: AppBlockDecision,
        now: TrustedPolicyTime,
        zone: ZoneId,
    ): Instant? {
        val trustedNow = now.asInstantOrNull() ?: return null
        val app = policy.apps.firstOrNull { it.package_name == packageName } ?: return null
        return when (decision.reason) {
            "temporarily_blocked" -> app.temporary_block_until
                ?.let { runCatching { Instant.parse(it) }.getOrNull() }
                ?.takeIf { it.isAfter(trustedNow) }
            "curfew" -> app.curfew?.let { curfewEndAt(it, trustedNow, zone) }
            "daily_limit" -> trustedNow.atZone(zone).toLocalDate().plusDays(1).atStartOfDay(zone).toInstant()
            "weekly_limit" -> trustedNow.atZone(zone).toLocalDate()
                .with(TemporalAdjusters.next(DayOfWeek.MONDAY))
                .atStartOfDay(zone)
                .toInstant()
            else -> null
        }
    }

    internal fun restrictionBoundaryReason(reason: String?): String? = when (reason) {
        "temporarily_blocked", "curfew", "daily_limit", "weekly_limit" -> reason
        else -> null
    }

    private fun curfewEndAt(curfew: AppBlockCurfew, now: Instant, zone: ZoneId): Instant? {
        val local = now.atZone(zone)
        val start = runCatching { LocalTime.parse(curfew.start) }.getOrNull() ?: return null
        val end = runCatching { LocalTime.parse(curfew.end) }.getOrNull() ?: return null
        val days = curfew.days.toSet()
        if (days.isEmpty()) return null
        val currentDay = local.dayOfWeek.value - 1
        val endDate = when {
            start == end && currentDay in days -> local.toLocalDate().plusDays(1)
            start < end && currentDay in days &&
                !local.toLocalTime().isBefore(start) && local.toLocalTime().isBefore(end) -> local.toLocalDate()
            start > end && local.toLocalTime() >= start && currentDay in days -> local.toLocalDate().plusDays(1)
            start > end && local.toLocalTime() < end && ((currentDay + 6) % 7) in days -> local.toLocalDate()
            else -> return null
        }
        return endDate.atTime(end).atZone(zone).toInstant()
    }
}
