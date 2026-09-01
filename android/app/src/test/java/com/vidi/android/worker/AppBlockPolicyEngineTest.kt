package com.vidi.android.worker

import com.vidi.android.data.api.AppBlockAppPolicy
import com.vidi.android.data.api.AppBlockCurfew
import com.vidi.android.data.api.AppBlockPolicy
import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AppBlockPolicyEngineTest {
    private val packageName = "com.example.student"

    private fun trusted(at: String) = TrustedPolicyTime.Available(Instant.parse(at))

    @Test
    fun bypassAllowsANormallyBlockedAppAtTheFinalEnforcementLayer() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(AppBlockAppPolicy(package_name = packageName, always_block = true)),
        )
        val policyDecision = AppBlockPolicyEngine.evaluate(
            policy,
            packageName,
            trusted("2026-01-01T12:00:00Z"),
        )

        assertTrue(policyDecision.blocked)
        assertFalse(BlockingBypassPolicy.finalAppBlockDecision(policyDecision, true).blocked)
    }

    @Test
    fun appBlockingRemainsEnforcedWhenBypassIsOff() {
        val blocked = AppBlockDecision(blocked = true, reason = "always_blocked")

        assertEquals(
            blocked,
            BlockingBypassPolicy.finalAppBlockDecision(blocked, false),
        )
    }

    @Test
    fun precedenceIsTemporaryThenAlwaysThenCurfewThenQuota() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(
                AppBlockAppPolicy(
                    package_name = packageName,
                    always_block = true,
                    temporary_block_until = "2026-01-01T12:00:00Z",
                    curfew = AppBlockCurfew("00:00", "23:59", listOf(3)),
                    daily_allowance_ms = 1_000L,
                ),
            ),
        )
        assertEquals(
            "temporarily_blocked",
            AppBlockPolicyEngine.evaluate(policy, packageName, trusted("2026-01-01T10:00:00Z")).reason,
        )
        assertEquals(
            "always_blocked",
            AppBlockPolicyEngine.evaluate(policy, packageName, trusted("2026-01-01T13:00:00Z")).reason,
        )
    }

    @Test
    fun overnightCurfewUsesTheStartDayAndEndIsExclusive() {
        val curfew = AppBlockCurfew("22:00", "07:00", listOf(0))
        val zone = ZoneId.of("UTC")
        assertTrue(AppBlockPolicyEngine.isInCurfew(curfew, Instant.parse("2026-01-05T23:00:00Z"), zone))
        assertTrue(AppBlockPolicyEngine.isInCurfew(curfew, Instant.parse("2026-01-06T06:59:59Z"), zone))
        assertFalse(AppBlockPolicyEngine.isInCurfew(curfew, Instant.parse("2026-01-06T07:00:00Z"), zone))
    }

    @Test
    fun quotaBlocksOnlyAfterAllowanceIsConsumedAndUsesSchoolTimezone() {
        val policy = AppBlockPolicy(
            school_timezone = "Asia/Tokyo",
            apps = listOf(
                AppBlockAppPolicy(package_name = packageName, daily_allowance_ms = 60_000L),
            ),
        )
        val now = trusted("2026-01-01T15:30:00Z")
        assertFalse(
            AppBlockPolicyEngine.evaluate(
                policy,
                packageName,
                now,
                AppBlockUsage(dailyMs = 59_999L),
            ).blocked,
        )
        assertEquals(
            "daily_limit",
            AppBlockPolicyEngine.evaluate(
                policy,
                packageName,
                now,
                AppBlockUsage(dailyMs = 60_000L),
            ).reason,
        )
    }

    @Test
    fun availabilityForTemporaryBlockUsesThePolicyExpiry() {
        val policy = AppBlockPolicy(
            school_timezone = "Europe/Istanbul",
            apps = listOf(
                AppBlockAppPolicy(
                    package_name = packageName,
                    temporary_block_until = "2026-01-01T12:00:00Z",
                ),
            ),
        )
        val now = trusted("2026-01-01T10:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(policy, packageName, now)
        assertEquals(
            Instant.parse("2026-01-01T12:00:00Z"),
            AppBlockPolicyEngine.restrictionBoundary(
                policy,
                packageName,
                decision,
                now,
                ZoneId.of("Europe/Istanbul"),
            ),
        )
    }

    @Test
    fun unavailableTrustedTimeBlocksConservatively() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(
                AppBlockAppPolicy(package_name = packageName, always_block = false),
            ),
        )
        assertEquals(
            "blocked_conservative",
            AppBlockPolicyEngine.evaluate(
                policy,
                packageName,
                TrustedPolicyTime.Unavailable("reboot"),
            ).reason,
        )
        assertNull(
            AppBlockPolicyEngine.restrictionBoundary(
                policy,
                packageName,
                AppBlockDecision(blocked = true, reason = "blocked_conservative"),
                TrustedPolicyTime.Unavailable("reboot"),
                ZoneId.of("UTC"),
            ),
        )
    }

    @Test
    fun dailyPlusWeeklyExhaustedShowsOnlyDailyResetBoundary() {
        val policy = AppBlockPolicy(
            school_timezone = "Europe/Istanbul",
            apps = listOf(
                AppBlockAppPolicy(
                    package_name = packageName,
                    daily_allowance_ms = 1_000L,
                    weekly_allowance_ms = 1_000L,
                ),
            ),
        )
        val now = trusted("2026-08-11T09:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(
            policy,
            packageName,
            now,
            AppBlockUsage(dailyMs = 10_000L, weeklyMs = 10_000L),
            ZoneId.of("Europe/Istanbul"),
        )
        assertEquals("daily_limit", decision.reason)
        val boundary = AppBlockPolicyEngine.restrictionBoundary(
            policy, packageName, decision, now, ZoneId.of("Europe/Istanbul"),
        )
        assertEquals(
            "2026-08-11T21:00:00Z",
            boundary!!.toString(),
        )
        assertEquals("daily_limit", AppBlockPolicyEngine.restrictionBoundaryReason(decision.reason))
    }

    @Test
    fun temporaryPlusAlwaysShowsOnlyTemporaryEndBoundary() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(
                AppBlockAppPolicy(
                    package_name = packageName,
                    temporary_block_until = "2026-08-11T14:00:00Z",
                    always_block = true,
                ),
            ),
        )
        val now = trusted("2026-08-11T10:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(policy, packageName, now)
        assertEquals("temporarily_blocked", decision.reason)
        assertEquals(
            Instant.parse("2026-08-11T14:00:00Z"),
            AppBlockPolicyEngine.restrictionBoundary(
                policy, packageName, decision, now, ZoneId.of("UTC"),
            ),
        )
    }

    @Test
    fun temporaryPlusCurfewShowsOnlyTemporaryEndBoundary() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(
                AppBlockAppPolicy(
                    package_name = packageName,
                    temporary_block_until = "2026-08-11T14:00:00Z",
                    curfew = AppBlockCurfew("20:00", "06:00", listOf(3, 4, 5, 6, 0, 1, 2)),
                ),
            ),
        )
        val now = trusted("2026-08-11T10:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(policy, packageName, now)
        assertEquals("temporarily_blocked", decision.reason)
        assertEquals(
            Instant.parse("2026-08-11T14:00:00Z"),
            AppBlockPolicyEngine.restrictionBoundary(
                policy, packageName, decision, now, ZoneId.of("UTC"),
            ),
        )
    }

    @Test
    fun curfewPlusDailyExhaustedShowsOnlyCurfewBoundary() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(
                AppBlockAppPolicy(
                    package_name = packageName,
                    curfew = AppBlockCurfew("22:00", "07:00", listOf(1)),
                    daily_allowance_ms = 1_000L,
                ),
            ),
        )
        val now = trusted("2026-08-11T23:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(
            policy, packageName, now, AppBlockUsage(dailyMs = 10_000L),
        )
        assertEquals("curfew", decision.reason)
        val boundary = AppBlockPolicyEngine.restrictionBoundary(
            policy, packageName, decision, now, ZoneId.of("UTC"),
        )
        assertEquals("curfew", AppBlockPolicyEngine.restrictionBoundaryReason(decision.reason))
        assertEquals("2026-08-12T07:00:00Z", boundary!!.toString())
    }

    @Test
    fun alwaysBlockProducesNoAvailabilityTimestamp() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(
                AppBlockAppPolicy(package_name = packageName, always_block = true),
            ),
        )
        val now = trusted("2026-08-11T10:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(policy, packageName, now)
        assertEquals("always_blocked", decision.reason)
        assertNull(
            AppBlockPolicyEngine.restrictionBoundary(policy, packageName, decision, now, ZoneId.of("UTC")),
        )
        assertNull(AppBlockPolicyEngine.restrictionBoundaryReason(decision.reason))
    }

    @Test
    fun schoolTimezoneStillControlsLocalBoundaries() {
        val policy = AppBlockPolicy(
            school_timezone = "Asia/Tokyo",
            apps = listOf(
                AppBlockAppPolicy(package_name = packageName, daily_allowance_ms = 1_000L),
            ),
        )
        val now = trusted("2026-08-11T14:30:00Z")
        val decision = AppBlockPolicyEngine.evaluate(
            policy, packageName, now, AppBlockUsage(dailyMs = 10_000L), ZoneId.of("Asia/Tokyo"),
        )
        val boundary = AppBlockPolicyEngine.restrictionBoundary(
            policy, packageName, decision, now, ZoneId.of("Asia/Tokyo"),
        )
        assertEquals("2026-08-11T15:00:00Z", boundary!!.toString())
    }

    @Test
    fun dstBoundaryDailyResetUsesSchoolZoneMidnight() {
        val policy = AppBlockPolicy(
            school_timezone = "America/New_York",
            apps = listOf(
                AppBlockAppPolicy(package_name = packageName, daily_allowance_ms = 1_000L),
            ),
        )
        val now = trusted("2026-03-08T04:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(
            policy, packageName, now, AppBlockUsage(dailyMs = 10_000L), ZoneId.of("America/New_York"),
        )
        val boundary = AppBlockPolicyEngine.restrictionBoundary(
            policy, packageName, decision, now, ZoneId.of("America/New_York"),
        )
        assertEquals("2026-03-08T05:00:00Z", boundary!!.toString())
    }

    @Test
    fun validTemporaryExpiryUsesTrustedNow() {
        val policy = AppBlockPolicy(
            school_timezone = "UTC",
            apps = listOf(
                AppBlockAppPolicy(
                    package_name = packageName,
                    temporary_block_until = "2026-08-11T14:00:00Z",
                ),
            ),
        )
        // Wall clock says later; trusted says still blocked.
        assertTrue(
            AppBlockPolicyEngine.evaluate(policy, packageName, trusted("2026-08-11T13:00:00Z")).blocked,
        )
        assertFalse(
            AppBlockPolicyEngine.evaluate(policy, packageName, trusted("2026-08-11T14:00:01Z")).blocked,
        )
    }
}
