package com.vidi.android.update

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
            reconcileMandatoryUpdateNotification(UpdateRequirement.NONE, notificationPresent = true),
        )
        assertEquals(
            MandatoryUpdateNotificationAction.CLEAR,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.FLEXIBLE,
                notificationPresent = true,
            ),
        )
        assertEquals(
            MandatoryUpdateNotificationAction.SHOW,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.IMMEDIATE,
                notificationPresent = false,
            ),
        )
        assertEquals(
            MandatoryUpdateNotificationAction.KEEP,
            reconcileMandatoryUpdateNotification(
                UpdateRequirement.IMMEDIATE,
                notificationPresent = true,
            ),
        )
    }

    private fun notificationRequired(
        current: Long,
        latest: Long?,
        minimum: Long?,
    ): Boolean = reconcileMandatoryUpdateNotification(
        requirement = decideUpdateRequirement(current, latest, minimum),
        notificationPresent = false,
    ) == MandatoryUpdateNotificationAction.SHOW
}
