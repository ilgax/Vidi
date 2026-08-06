package com.vidi.android.worker

import com.vidi.android.data.api.ScreenTimeEntryBody
import org.junit.Assert.assertEquals
import org.junit.Test

class StealthVpnPolicyTest {
    @Test
    fun inactiveStealthExcludesOnlyTheVpnAppItself() {
        assertEquals(
            setOf("dev.ilgax.vidi"),
            StealthVpnPolicy.builderExclusions(
                stealthActive = false,
                hiddenPackages = setOf("com.instagram.android", "com.google.android.youtube"),
                selfPackage = "dev.ilgax.vidi",
            ),
        )
    }

    @Test
    fun activeStealthMergesHiddenPackagesWithSelf() {
        assertEquals(
            setOf("dev.ilgax.vidi", "com.instagram.android", "com.google.android.youtube"),
            StealthVpnPolicy.builderExclusions(
                stealthActive = true,
                hiddenPackages = setOf("com.instagram.android", "com.google.android.youtube"),
                selfPackage = "dev.ilgax.vidi",
            ),
        )
    }

    @Test
    fun activeStealthDropsBlankAndSelfEntriesFromHiddenList() {
        val result = StealthVpnPolicy.builderExclusions(
            stealthActive = true,
            hiddenPackages = setOf("", "  ", "dev.ilgax.vidi", "com.example.app"),
            selfPackage = "dev.ilgax.vidi",
        )
        assertEquals(setOf("dev.ilgax.vidi", "com.example.app"), result)
    }

    @Test
    fun hiddenListWithoutSelfStillKeepsSelfExcluded() {
        val result = StealthVpnPolicy.builderExclusions(
            stealthActive = true,
            hiddenPackages = setOf("com.example.app"),
            selfPackage = "dev.ilgax.vidi",
        )
        assert(result.contains("dev.ilgax.vidi"))
    }

    @Test
    fun emptyHiddenListWithActiveStealthStillExcludesSelf() {
        assertEquals(
            setOf("dev.ilgax.vidi"),
            StealthVpnPolicy.builderExclusions(
                stealthActive = true,
                hiddenPackages = emptySet(),
                selfPackage = "dev.ilgax.vidi",
            ),
        )
    }
}

class ScreenTimeRedactionPolicyTest {
    private fun entry(packageName: String, foregroundMs: Long = 1_000L) =
        ScreenTimeEntryBody(
            package_name = packageName,
            app_label = packageName,
            foreground_ms = foregroundMs,
        )

    private val allEntries = listOf(
        entry("com.instagram.android", 10_000),
        entry("com.google.android.youtube", 5_000),
        entry("com.whatsapp", 3_000),
    )

    @Test
    fun redactsHiddenPackagesAndKeepsOthers() {
        val result = ScreenTimeRedactionPolicy.redact(
            allEntries,
            setOf("com.instagram.android"),
        )
        assertEquals(
            listOf("com.google.android.youtube", "com.whatsapp"),
            result.map(ScreenTimeEntryBody::package_name),
        )
    }

    @Test
    fun emptyHiddenSetReturnsInputUnchanged() {
        val result = ScreenTimeRedactionPolicy.redact(allEntries, emptySet())
        assertEquals(allEntries, result)
    }

    @Test
    fun allHiddenLeavesEmptyResult() {
        val result = ScreenTimeRedactionPolicy.redact(
            allEntries,
            setOf("com.instagram.android", "com.google.android.youtube", "com.whatsapp"),
        )
        assertEquals(emptyList<ScreenTimeEntryBody>(), result)
    }

    @Test
    fun hiddenPackagesNotPresentAreIgnored() {
        val result = ScreenTimeRedactionPolicy.redact(
            allEntries,
            setOf("com.nonexistent.app"),
        )
        assertEquals(allEntries, result)
    }

    @Test
    fun inputListIsNotMutated() {
        val original = allEntries.toList()
        ScreenTimeRedactionPolicy.redact(allEntries, setOf("com.instagram.android"))
        assertEquals(original, allEntries)
    }
}
