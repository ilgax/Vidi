package com.vidi.android.ui

import android.provider.Settings
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class LockAlertSettingsPolicyTest {
    @Test
    fun notificationAndFullScreenSettingsRemainSeparate() {
        val notification = LockAlertSettingsPolicy.notification("dev.ilgax.vidi")
        val fullScreen = LockAlertSettingsPolicy.fullScreenIntent("dev.ilgax.vidi")

        assertEquals(Settings.ACTION_APP_NOTIFICATION_SETTINGS, notification.action)
        assertEquals(
            "dev.ilgax.vidi",
            notification.extras[Settings.EXTRA_APP_PACKAGE],
        )
        assertNull(notification.dataUri)

        assertEquals(Settings.ACTION_MANAGE_APP_USE_FULL_SCREEN_INTENT, fullScreen.action)
        assertEquals("package:dev.ilgax.vidi", fullScreen.dataUri)
        assertEquals(emptyMap<String, String>(), fullScreen.extras)
    }
}
