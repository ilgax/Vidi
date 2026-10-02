package com.vidi.android.worker

import com.vidi.android.data.api.AppSnapshotEntryBody
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AppInventoryPolicyTest {
    private val now = 1_800_000_000_000L

    @Test
    fun normalizeSortsDeduplicatesAndDropsInvalidPackages() {
        val apps = AppInventoryPolicy.normalize(
            listOf(
                AppSnapshotEntryBody("com.zeta", "Zeta"),
                AppSnapshotEntryBody("com.alpha", "Alpha"),
                AppSnapshotEntryBody("com.alpha", "Alpha again"),
                AppSnapshotEntryBody(" com.space", "Space"),
                AppSnapshotEntryBody("", "Blank"),
                AppSnapshotEntryBody("a".repeat(AppInventoryPolicy.MAX_PACKAGE_LENGTH + 1), "Long"),
            ),
        )
        assertEquals(listOf("com.alpha", "com.zeta"), apps.map { it.package_name })
        assertEquals("Alpha", apps.first().label)
    }

    @Test
    fun cleanLabelKeepsOneTrimmedLine() {
        assertEquals("Ödev Takip", AppInventoryPolicy.cleanLabel("  Ödev\nTakip \t"))
        assertNull(AppInventoryPolicy.cleanLabel(" \n "))
        assertEquals(AppInventoryPolicy.MAX_LABEL_LENGTH, AppInventoryPolicy.cleanLabel("x".repeat(400))!!.length)
    }

    @Test
    fun fingerprintIgnoresInstallTimesButNotMembership() {
        val base = listOf(AppSnapshotEntryBody("com.a", "A", 1L))
        assertEquals(
            AppInventoryPolicy.fingerprint(base),
            AppInventoryPolicy.fingerprint(listOf(AppSnapshotEntryBody("com.a", "A", 2L))),
        )
        assertNotEquals(
            AppInventoryPolicy.fingerprint(base),
            AppInventoryPolicy.fingerprint(base + AppSnapshotEntryBody("com.b", "B")),
        )
    }

    @Test
    fun uploadsOnChangeNewEnrollmentOrDailyResend() {
        fun decide(fingerprint: String = "f", device: String = "d", lastAt: Long = now - 1_000) =
            AppInventoryPolicy.shouldUpload(fingerprint, device, "f", "d", lastAt, now)
        assertFalse(decide())
        assertTrue(decide(fingerprint = "g"))
        assertTrue(decide(device = "other"))
        assertTrue(decide(lastAt = now - AppInventoryPolicy.RESEND_INTERVAL_MS))
        // A wall clock moved backwards must not suppress uploads indefinitely.
        assertTrue(decide(lastAt = now + 60_000))
        assertTrue(AppInventoryPolicy.shouldUpload("f", "d", null, null, 0L, now))
    }
}
