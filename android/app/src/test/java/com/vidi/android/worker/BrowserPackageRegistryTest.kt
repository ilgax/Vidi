package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class BrowserPackageRegistryTest {
    @Test
    fun dynamicallyDiscoveredVivaldiIsRecognizedWithoutFallbackEntry() {
        val registry = registry { listOf("com.vivaldi.browser") }

        registry.refresh()

        assertTrue(registry.isBrowser("com.vivaldi.browser"))
        assertFalse("com.vivaldi.browser" in BrowserPackageRegistry.FALLBACK_BROWSER_PACKAGES)
    }

    @Test
    fun futureBrowserPackagesWorkWithoutCodeChanges() {
        val registry = registry { listOf("org.example.futurebrowser") }

        registry.refresh()

        assertEquals(
            setOf("org.example.futurebrowser"),
            registry.discoveredPackagesForTest(),
        )
        assertTrue(registry.isBrowser("org.example.futurebrowser"))
    }

    @Test
    fun undiscoveredNonBrowserPackagesRemainUnrecognized() {
        val registry = registry { listOf("org.example.futurebrowser") }

        registry.refresh()

        assertFalse(registry.isBrowser("com.instagram.android"))
    }

    @Test
    fun fallbackBrowsersRemainRecognizedWhenDiscoveryIsEmpty() {
        val registry = registry { emptyList<String>() }

        registry.refresh()

        assertTrue(registry.isBrowser("com.android.chrome"))
        assertTrue(registry.isBrowser("org.mozilla.firefox"))
        assertTrue(registry.isBrowser("com.brave.browser"))
    }

    @Test
    fun discoveryResultsAreDeduplicated() {
        val registry = registry {
            listOf("org.example.futurebrowser", "org.example.futurebrowser")
        }

        registry.refresh()

        assertEquals(
            setOf("org.example.futurebrowser"),
            registry.discoveredPackagesForTest(),
        )
        assertTrue(registry.isBrowser("org.example.futurebrowser"))
    }

    @Test
    fun refreshReplacesThePreviousDiscoveredSnapshot() {
        var discovered = listOf("browser.a")
        val registry = registry { discovered }

        registry.refresh()
        assertTrue(registry.isBrowser("browser.a"))

        discovered = listOf("browser.b")
        registry.refresh()

        assertFalse(registry.isBrowser("browser.a"))
        assertTrue(registry.isBrowser("browser.b"))
    }

    @Test
    fun discoveryFailureLeavesFallbackBrowsersUsable() {
        val registry = registry {
            error("PackageManager unavailable")
        }

        registry.refresh()

        assertTrue(registry.isBrowser("com.android.chrome"))
        assertTrue(registry.isBrowser("org.mozilla.firefox"))
        assertFalse(registry.isBrowser("org.example.futurebrowser"))
    }

    @Test
    fun packageManagerExceptionDoesNotEscapeRefresh() {
        val registry = registry {
            throw IllegalStateException("query failed")
        }

        registry.refresh()
    }

    @Test
    fun nullPackageNameIsNotABrowser() {
        val registry = registry { listOf("org.example.futurebrowser") }

        registry.refresh()

        assertFalse(registry.isBrowser(null))
    }

    @Test
    fun packageAddedEventTriggersRefresh() {
        var discovered = listOf("browser.a")
        val registry = registry { discovered }
        registry.refresh()
        val coordinator = BrowserPackageRefreshCoordinator(registry::refresh)

        discovered = listOf("browser.b")
        coordinator.onPackageChange("android.intent.action.PACKAGE_ADDED", "package")

        assertFalse(registry.isBrowser("browser.a"))
        assertTrue(registry.isBrowser("browser.b"))
    }

    @Test
    fun packageRemovalEventRefreshesAndRemovesDynamicBrowser() {
        var discovered = listOf("browser.a")
        val registry = registry { discovered }
        registry.refresh()
        val coordinator = BrowserPackageRefreshCoordinator(registry::refresh)

        discovered = emptyList()
        coordinator.onPackageChange("android.intent.action.PACKAGE_REMOVED", "package")

        assertFalse(registry.isBrowser("browser.a"))
    }

    @Test
    fun packageReplacementEventRefreshesSafely() {
        var discovered = listOf("browser.a")
        val registry = registry { discovered }
        registry.refresh()
        val coordinator = BrowserPackageRefreshCoordinator(registry::refresh)

        discovered = listOf("browser.b")
        coordinator.onPackageChange("android.intent.action.PACKAGE_REPLACED", "package")

        assertFalse(registry.isBrowser("browser.a"))
        assertTrue(registry.isBrowser("browser.b"))
    }

    @Test
    fun unrelatedIntentDoesNotTriggerRefresh() {
        var refreshCount = 0
        val coordinator = BrowserPackageRefreshCoordinator { refreshCount++ }

        coordinator.onPackageChange("android.intent.action.PACKAGE_ADDED", "https")
        coordinator.onPackageChange("android.intent.action.VIEW", "package")

        assertEquals(0, refreshCount)
    }

    @Test
    fun browserPackageChangeActionsStayNarrow() {
        assertEquals(
            setOf(
                "android.intent.action.PACKAGE_ADDED",
                "android.intent.action.PACKAGE_CHANGED",
                "android.intent.action.PACKAGE_REMOVED",
                "android.intent.action.PACKAGE_REPLACED",
            ),
            BrowserPackageRegistry.browserPackageChangeActions(),
        )
    }

    private fun registry(discover: () -> Iterable<String>): BrowserPackageRegistry =
        BrowserPackageRegistry(
            discoverBrowserPackages = discover,
            logWarning = { _, _, _ -> },
        )
}
