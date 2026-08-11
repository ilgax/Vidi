package com.vidi.android.worker

import com.vidi.android.data.api.AppBlockAppPolicy
import com.vidi.android.data.api.AppBlockCurfew
import com.vidi.android.data.api.AppBlockPolicy
import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AppBlockPolicyEngineTest {
    private val packageName = "com.example.student"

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
            AppBlockPolicyEngine.evaluate(
                policy,
                packageName,
                Instant.parse("2026-01-01T10:00:00Z"),
            ).reason,
        )
        assertEquals(
            "always_blocked",
            AppBlockPolicyEngine.evaluate(
                policy,
                packageName,
                Instant.parse("2026-01-01T13:00:00Z"),
            ).reason,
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
        val now = Instant.parse("2026-01-01T15:30:00Z")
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
        val now = Instant.parse("2026-01-01T10:00:00Z")
        val decision = AppBlockPolicyEngine.evaluate(policy, packageName, now)
        assertEquals(
            Instant.parse("2026-01-01T12:00:00Z"),
            AppBlockPolicyEngine.nextAvailableAt(policy, packageName, decision, now, ZoneId.of("Europe/Istanbul")),
        )
    }
}
