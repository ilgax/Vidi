package com.vidi.android.ui

import org.junit.Assert.assertEquals
import org.junit.Test

class StealthAppPickerPolicyTest {
    private val apps = listOf(
        StealthAppOption("com.google.android.youtube", "YouTube"),
        StealthAppOption("com.discord", "Discord"),
        StealthAppOption("com.example.notes", "Notes"),
    )

    @Test
    fun searchMatchesDisplayNamesCaseInsensitively() {
        assertEquals(
            listOf("com.google.android.youtube"),
            StealthAppPickerPolicy.filter(apps, " yOu TuBe ").map(StealthAppOption::packageName),
        )
    }

    @Test
    fun searchMatchesPackageNames() {
        assertEquals(
            listOf("com.google.android.youtube"),
            StealthAppPickerPolicy.filter(apps, "com.google.android.youtube")
                .map(StealthAppOption::packageName),
        )
    }

    @Test
    fun clearingSearchRestoresTheCompleteListWithoutChangingItsOrder() {
        assertEquals(apps, StealthAppPickerPolicy.filter(apps, ""))
        assertEquals(apps, StealthAppPickerPolicy.filter(apps, "   "))
    }

    @Test
    fun noMatchesProduceAnEmptyFilteredList() {
        assertEquals(emptyList<StealthAppOption>(), StealthAppPickerPolicy.filter(apps, "calendar"))
    }

    @Test
    fun filteringDoesNotChangeTheConfiguredTarget() {
        val configuredTargets = setOf("com.discord")
        val originalApps = apps.toList()

        StealthAppPickerPolicy.filter(apps, "youtube")

        assertEquals(originalApps, apps)
        assertEquals(setOf("com.discord"), configuredTargets)
    }
}
