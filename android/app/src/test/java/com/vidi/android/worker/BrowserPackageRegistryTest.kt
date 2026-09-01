package com.vidi.android.worker

import android.content.Intent
import android.content.pm.PackageManager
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
    fun laterDiscoveryFailurePreservesLastKnownGoodDynamicSnapshot() {
        var shouldFail = false
        val registry = registry {
            if (shouldFail) throw IllegalStateException("query failed")
            listOf("com.vivaldi.browser")
        }

        registry.refresh()
        shouldFail = true
        registry.refresh()

        assertTrue(registry.isBrowser("com.vivaldi.browser"))
    }

    @Test
    fun successfulEmptyRefreshClearsThePreviousDynamicSnapshot() {
        var discovered = listOf("com.vivaldi.browser")
        val registry = registry { discovered }

        registry.refresh()
        discovered = emptyList()
        registry.refresh()

        assertFalse(registry.isBrowser("com.vivaldi.browser"))
        assertEquals(emptySet<String>(), registry.discoveredPackagesForTest())
    }

    @Test
    fun packageManagerExceptionDoesNotEscapeRefresh() {
        val registry = registry {
            throw IllegalStateException("query failed")
        }

        registry.refresh()
        assertEquals(emptySet<String>(), registry.discoveredPackagesForTest())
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

    @Test
    fun productionDiscoveryProbesGenericHttpAndHttpsWithConservativeFlags() {
        val probes = browserDiscoveryProbes()

        assertEquals(listOf("http", "https"), probes.map { it.scheme })
        assertTrue(probes.all { it.action == Intent.ACTION_VIEW })
        assertTrue(probes.all { it.category == Intent.CATEGORY_BROWSABLE })
        assertTrue(probes.all { it.host.endsWith(".invalid") })
        assertTrue(probes.all { it.uri == "${it.scheme}://${it.host}/" })
        assertTrue(probes.all { it.flags == PackageManager.MATCH_ALL.toLong() })
    }

    @Test
    fun productionDiscoveryBuildsConservativePackageManagerQueries() {
        val calls = mutableListOf<BrowserDiscoveryProbe>()

        val discovered = BrowserPackageDiscovery { probe ->
            calls += probe
            when (probe.scheme) {
                "http" -> listOf("browser.shared", "browser.http-only")
                "https" -> listOf("browser.shared", "browser.https-only")
                else -> error("unexpected probe scheme")
            }
        }.discover()

        assertEquals(listOf("http", "https"), calls.map { it.scheme })
        assertTrue(calls.all { it.action == Intent.ACTION_VIEW })
        assertTrue(calls.all { it.category == Intent.CATEGORY_BROWSABLE })
        assertTrue(calls.all { it.host == "vidi-browser-probe.invalid" })
        assertTrue(calls.all { it.flags == PackageManager.MATCH_ALL.toLong() })
        assertEquals(setOf("browser.shared"), discovered)
    }

    private fun registry(discover: () -> Iterable<String>): BrowserPackageRegistry =
        BrowserPackageRegistry(
            discoverBrowserPackages = discover,
            logWarning = { _, _, _ -> },
        )
}
