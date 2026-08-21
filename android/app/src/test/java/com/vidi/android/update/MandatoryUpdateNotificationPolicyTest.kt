package com.vidi.android.update

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class MandatoryUpdateNotificationPolicyTest {
    @Test
    fun supportedAndOptionalPoliciesDoNotShowMandatoryNotification() {
        assertFalse(notificationRequired(1102, latest = 1102, minimum = 1102))
        assertFalse(notificationRequired(1101, latest = 1102, minimum = 1101))
    }

    @Test
    fun belowMinimumShowsMandatoryNotification() {
        assertTrue(notificationRequired(1101, latest = 1102, minimum = 1102))
    }

    @Test
    fun invalidOrDisabledPoliciesDoNotShowMandatoryNotification() {
        assertFalse(notificationRequired(1101, latest = 1101, minimum = 1102))
        assertFalse(notificationRequired(1101, latest = null, minimum = null))
    }

    @Test
    fun notificationStateReconciliationIsIdempotent() {
        assertEquals(
            MandatoryUpdateNotificationAction.CLEAR,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.NONE,
                MandatoryUpdateNotificationState.CURRENT_CHANNEL,
            ),
        )
        assertEquals(
            MandatoryUpdateNotificationAction.CLEAR,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.FLEXIBLE,
                MandatoryUpdateNotificationState.LEGACY_CHANNEL,
            ),
        )
        assertEquals(
            MandatoryUpdateNotificationAction.SHOW,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.IMMEDIATE,
                MandatoryUpdateNotificationState.ABSENT,
            ),
        )
        assertEquals(
            MandatoryUpdateNotificationAction.KEEP,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.IMMEDIATE,
                MandatoryUpdateNotificationState.CURRENT_CHANNEL,
            ),
        )
        assertEquals(
            MandatoryUpdateNotificationAction.MIGRATE,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.IMMEDIATE,
                MandatoryUpdateNotificationState.LEGACY_CHANNEL,
            ),
        )
    }

    @Test
    fun blockedNotificationsDoNotChangeForegroundRequirementEvaluation() {
        assertEquals(
            UpdateRequirement.IMMEDIATE,
            decideUpdateRequirement(
                currentVersionCode = 1101,
                latestVersionCode = 1102,
                minimumVersionCode = 1102,
            ),
        )

        val source = notificationSource()
        assertTrue(source.contains("NotificationAvailability.BLOCKED"))
        assertTrue(source.contains("manager.areNotificationsEnabled()"))
        assertTrue(source.contains("catch (_: SecurityException)"))
    }

    @Test
    fun mandatoryNotificationUsesAnAlertingPersistentConfiguration() {
        val source = notificationSource()

        assertTrue(source.contains("LEGACY_CHANNEL_ID = \"app_update_required\""))
        assertTrue(source.contains("CHANNEL_ID = \"app_update_required_v2\""))
        assertTrue(source.contains("NotificationManager.IMPORTANCE_HIGH"))
        assertTrue(source.contains("NotificationCompat.PRIORITY_HIGH"))
        assertFalse(source.contains("NotificationManager.IMPORTANCE_LOW"))
        assertFalse(source.contains("NotificationCompat.PRIORITY_LOW"))
        assertFalse(source.contains(".setSilent(true)"))
        assertTrue(source.contains(".setOngoing(true)"))
        assertTrue(source.contains(".setAutoCancel(false)"))
        assertTrue(source.contains(".setOnlyAlertOnce(true)"))
    }

    @Test
    fun mandatoryNotificationStillOpensMainActivityWithRequiredUpdateExtra() {
        val source = notificationSource()

        assertTrue(source.contains("Intent(context, MainActivity::class.java)"))
        assertTrue(source.contains("putExtra(MainActivity.EXTRA_REQUIRED_UPDATE, true)"))
        assertFalse(source.contains("market://details"))
        assertFalse(source.contains("play.google.com/store/apps/details"))
    }

    @Test
    fun authoritativeUnenrollmentClearsCachedPolicyAndCoordinatorState() {
        val cache = appSource(
            "app/src/main/java/com/vidi/android/update/AppUpdatePolicyCache.kt",
        )
        val coordinator = appSource(
            "app/src/main/java/com/vidi/android/update/AppUpdateCoordinator.kt",
        )
        val heartbeat = appSource(
            "app/src/main/java/com/vidi/android/worker/HeartbeatWorker.kt",
        )
        val activity = appSource("app/src/main/java/com/vidi/android/MainActivity.kt")

        assertTrue(cache.contains("POLICY_REFRESH_ATTEMPT_KEY"))
        assertTrue(cache.contains("FLEXIBLE_SUPPRESSED_UNTIL_KEY"))
        assertTrue(coordinator.contains("policyRepository.clearForUnenrollment()"))
        assertTrue(coordinator.contains("MandatoryUpdateNotification.cancel"))
        assertTrue(coordinator.contains("installFlowGeneration != policyGeneration"))
        assertTrue(heartbeat.contains("CheckinOutcome.DEVICE_REMOVED"))
        assertTrue(heartbeat.contains("clearForUnenrollment(applicationContext)"))
        assertTrue(activity.contains("hasEnrolledDeviceIdentity"))
        assertTrue(activity.contains("appUpdateCoordinator.clearForUnenrollment()"))
        assertTrue(
            activity.indexOf("if (!hasEnrolledDeviceIdentity") <
                activity.indexOf("if (startupLockAction(lockState, ZonedDateTime.now())"),
        )
    }

    private fun notificationRequired(
        current: Long,
        latest: Long?,
        minimum: Long?,
    ): Boolean = reconcileMandatoryUpdateNotification(
        requirement = decideUpdateRequirement(current, latest, minimum),
        notificationState = MandatoryUpdateNotificationState.ABSENT,
    ) == MandatoryUpdateNotificationAction.SHOW

    private fun notificationSource(): String {
        var current = File(System.getProperty("user.dir") ?: ".").absoluteFile
        repeat(10) {
            val direct = File(
                current,
                "app/src/main/java/com/vidi/android/update/MandatoryUpdateNotification.kt",
            )
            if (direct.isFile) return direct.readText()

            val nested = File(
                current,
                "android/app/src/main/java/com/vidi/android/update/MandatoryUpdateNotification.kt",
            )
            if (nested.isFile) return nested.readText()

            current = current.parentFile ?: return@repeat
        }
        error("Android notification source not found")
    }

    private fun appSource(relativePath: String): String {
        var current = File(System.getProperty("user.dir") ?: ".").absoluteFile
        repeat(10) {
            val direct = File(current, relativePath)
            if (direct.isFile) return direct.readText()
            val nested = File(current, "android/$relativePath")
            if (nested.isFile) return nested.readText()
            current = current.parentFile ?: return@repeat
        }
        error("Android source not found: $relativePath")
    }
}
