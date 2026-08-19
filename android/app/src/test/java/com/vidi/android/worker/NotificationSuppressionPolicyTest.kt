package com.vidi.android.worker

import com.vidi.android.data.api.AppBlockAppPolicy
import com.vidi.android.data.api.AppBlockPolicy
import java.time.Instant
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
    fun unavailableStateFailsOpen() {
        val policy = policy(
            AppBlockAppPolicy(
                package_name = blockedPackage,
                always_block = true,
            ),
        )

        assertFalse(
            NotificationSuppressionPolicy(vidiPackage) {
                NotificationSuppressionState(
                    policy,
                    TrustedPolicyTime.Unavailable("state unavailable"),
                )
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
