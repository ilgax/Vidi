package com.vidi.android.worker

import com.vidi.android.data.api.AppBlockAppPolicy
import com.vidi.android.data.api.AppBlockPolicy
import java.time.Instant
import java.time.ZoneId
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class NotificationSuppressionPolicyTest {
    private val vidiPackage = "dev.ilgax.vidi"
    private val blockedPackage = "com.example.blocked"
    private val allowedPackage = "com.example.allowed"
    private val trustedNow = TrustedPolicyTime.Available(
        Instant.parse("2026-08-19T12:00:00Z"),
    )

    @Test
    fun blockedPackageIsSuppressed() {
        val policy = policy(
            AppBlockAppPolicy(
                package_name = blockedPackage,
                always_block = true,
            ),
        )

        assertTrue(
            NotificationSuppressionPolicy(vidiPackage) {
                NotificationSuppressionState(policy, trustedNow)
            }.shouldSuppressNotification(blockedPackage),
        )
    }

    @Test
    fun blockedPackageIsKeptWhenBypassIsOn() {
        val policy = policy(
            AppBlockAppPolicy(
                package_name = blockedPackage,
                always_block = true,
            ),
        )

        assertFalse(
            NotificationSuppressionPolicy(vidiPackage) {
                NotificationSuppressionState(policy, trustedNow, bypassBlocking = true)
            }.shouldSuppressNotification(blockedPackage),
        )
    }

    @Test
    fun notificationSuppressionRemainsActiveWhenBypassIsOff() {
        assertTrue(BlockingBypassPolicy.shouldSuppressNotification(true, false))
    }

    @Test
    fun noMatchingNotificationIsKeptWhenBypassIsOnOrOff() {
        assertFalse(BlockingBypassPolicy.shouldSuppressNotification(false, true))
        assertFalse(BlockingBypassPolicy.shouldSuppressNotification(false, false))
    }

    @Test
    fun allowedPackageIsKept() {
        val policy = policy(
            AppBlockAppPolicy(
                package_name = allowedPackage,
                always_block = false,
            ),
        )

        assertFalse(
            NotificationSuppressionPolicy(vidiPackage) {
                NotificationSuppressionState(policy, trustedNow)
            }.shouldSuppressNotification(allowedPackage),
        )
    }

    @Test
    fun ownPackageIsAlwaysKeptEvenIfMalformedPolicyListsItAsBlocked() {
        val policy = policy(
            AppBlockAppPolicy(
                package_name = vidiPackage,
                always_block = true,
            ),
        )

        assertFalse(
            NotificationSuppressionPolicy(vidiPackage) {
                NotificationSuppressionState(policy, trustedNow)
            }.shouldSuppressNotification(vidiPackage),
        )
    }

    @Test
    fun unavailableTrustedTimeUsesConservativePolicyDecision() {
        val policy = policy(
            AppBlockAppPolicy(
                package_name = blockedPackage,
                always_block = false,
            ),
        )
        val unavailable = TrustedPolicyTime.Unavailable("reboot")

        val decision = AppBlockPolicyEngine.evaluate(
            policy = policy,
            packageName = blockedPackage,
            now = unavailable,
            zone = ZoneId.of("UTC"),
        )

        assertTrue(decision.blocked)
        assertEquals("blocked_conservative", decision.reason)
        assertTrue(
            NotificationSuppressionPolicy(vidiPackage) {
                NotificationSuppressionState(policy, unavailable)
            }.shouldSuppressNotification(blockedPackage),
        )
    }

    @Test
    fun genuinelyUnavailableStateFailsOpen() {
        assertFalse(
            NotificationSuppressionPolicy(vidiPackage) {
                null
            }.shouldSuppressNotification(blockedPackage),
        )
        assertFalse(
            NotificationSuppressionPolicy(vidiPackage) {
                error("temporary state read failure")
            }.shouldSuppressNotification(blockedPackage),
        )
    }

    @Test
    fun unknownPackageIsKept() {
        val policy = policy(
            AppBlockAppPolicy(
                package_name = blockedPackage,
                always_block = true,
            ),
        )

        assertFalse(
            NotificationSuppressionPolicy(vidiPackage) {
                NotificationSuppressionState(policy, trustedNow)
            }.shouldSuppressNotification("com.example.not-in-policy"),
        )
    }

    private fun policy(app: AppBlockAppPolicy) = AppBlockPolicy(
        school_timezone = "UTC",
        apps = listOf(app),
    )
}
