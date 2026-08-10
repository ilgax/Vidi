package com.vidi.android.worker

import com.vidi.android.data.api.AppBlockCurfew
import com.vidi.android.data.api.AppBlockPolicy
import java.time.Instant
import java.time.LocalTime
import java.time.ZoneId

internal data class AppBlockDecision(
    val blocked: Boolean,
    val reason: String? = null,
)

internal object AppBlockPolicyEngine {
    fun evaluate(
        policy: AppBlockPolicy,
        packageName: String,
        now: Instant,
        usage: AppBlockUsage = AppBlockUsage(),
        zone: ZoneId = runCatching { ZoneId.of(policy.school_timezone) }.getOrDefault(ZoneId.of("UTC")),
    ): AppBlockDecision {
        val app = policy.apps.firstOrNull { it.package_name == packageName }
            ?: return AppBlockDecision(blocked = false)

        app.temporary_block_until?.let { expiresAt ->
            if (runCatching { now.isBefore(Instant.parse(expiresAt)) }.getOrDefault(false)) {
                return AppBlockDecision(true, "temporarily_blocked")
            }
        }
        if (app.always_block) return AppBlockDecision(true, "always_blocked")

        app.curfew?.let { curfew ->
            if (isInCurfew(curfew, now, zone)) return AppBlockDecision(true, "curfew")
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
}
