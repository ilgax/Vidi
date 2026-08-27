package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class BrowserAwareDnsClassifierTest {
    @Test
    fun recognizedBrowserPackagesAreMaintainedInOneRegistry() {
        assertTrue(AndroidBrowserPackages.isBrowser("com.android.chrome"))
        assertTrue(AndroidBrowserPackages.isBrowser("org.mozilla.firefox"))
        assertTrue(AndroidBrowserPackages.isBrowser("com.brave.browser"))
        assertFalse(AndroidBrowserPackages.isBrowser("com.instagram.android"))
        assertFalse(AndroidBrowserPackages.isBrowser("com.example.unknown"))
        assertFalse(AndroidBrowserPackages.isBrowser(null))
    }

    @Test
    fun normalizerHandlesCaseTrailingDotsSubdomainsAndPublicSuffixes() {
        assertEquals(
            DnsDomainNormalizer.NormalizedDomain("www.reddit.com", "reddit.com"),
            DnsDomainNormalizer.normalize("  WWW.Reddit.COM. "),
        )
        assertEquals(
            DnsDomainNormalizer.NormalizedDomain("api.example.co.uk", "example.co.uk"),
            DnsDomainNormalizer.normalize("api.example.co.uk"),
        )
        assertNull(DnsDomainNormalizer.normalize(""))
        assertNull(DnsDomainNormalizer.normalize("bad..example.com"))
        assertNull(DnsDomainNormalizer.normalize("-bad.example.com"))
    }

    @Test
    fun freshForegroundSnapshotAcceptsChromeFirefoxAndNonBrowserPackages() {
        val chrome = snapshot("com.android.chrome", observedAtElapsed = 1_000L)
        val firefox = snapshot("org.mozilla.firefox", observedAtElapsed = 1_000L)
        val instagram = snapshot("com.instagram.android", observedAtElapsed = 1_000L)
        assertEquals("com.android.chrome", chrome.freshAt(2_999L, 2_000L)?.packageName)
        assertEquals("org.mozilla.firefox", firefox.freshAt(2_999L, 2_000L)?.packageName)
        assertEquals("com.instagram.android", instagram.freshAt(2_999L, 2_000L)?.packageName)
        assertNull(chrome.freshAt(3_001L, 2_000L))
        // A null snapshot is the expected Usage Access unavailable state.
        assertNull((null as ForegroundAppSnapshot?).freshAt(1_000L, 2_000L))
    }

    @Test
    fun chromeWebsiteBurstProducesOneHighConfidenceBrowsingCluster() {
        val harness = harness("com.android.chrome")
        assertEquals(DnsTrafficClassification.UNKNOWN, harness.observe("reddit.com").classification)
        harness.advance(100)
        val browsing = harness.observe("www.reddit.com")
        assertEquals(DnsTrafficClassification.BROWSING, browsing.classification)
        assertEquals("reddit.com", browsing.site)
        assertEquals("com.android.chrome", browsing.foregroundPackage)
        assertTrue(browsing.confidence >= 0.8)
        assertEquals(2, browsing.dnsQueryCount)

        harness.advance(100)
        val related = harness.observe("redditstatic.com")
        assertEquals(DnsTrafficClassification.BROWSING, related.classification)
        assertEquals("reddit.com", related.site)
        assertEquals(3, related.dnsQueryCount)
    }

    @Test
    fun firefoxWebsiteBurstProducesBrowsing() {
        val harness = harness("org.mozilla.firefox")
        harness.observe("mozilla.org")
        harness.advance(100)
        val browsing = harness.observe("www.mozilla.org")
        assertEquals(DnsTrafficClassification.BROWSING, browsing.classification)
        assertEquals("mozilla.org", browsing.site)
    }

    @Test
    fun browserCorrelationUsesTheSharedTrackerSnapshotWithoutAnAppBlockPolicy() {
        // The classifier has no policy dependency; VidiVpnService starts the
        // shared tracker for the whole VPN lifetime before app blocking reads
        // it. This models an enrolled device with app blocking disabled.
        val harness = harness("com.android.chrome")
        harness.observe("example.com")
        harness.advance(100)
        assertEquals(
            DnsTrafficClassification.BROWSING,
            harness.observe("www.example.com").classification,
        )
    }

    @Test
    fun appApiAndLauncherTelemetryAreNeverBrowsing() {
        val instagram = harness("com.instagram.android")
        assertEquals(
            DnsTrafficClassification.BACKGROUND,
            instagram.observe("i.instagram.com").classification,
        )
        instagram.advance(100)
        assertEquals(
            DnsTrafficClassification.BACKGROUND,
            instagram.observe("graph.instagram.com").classification,
        )

        val launcher = harness("com.android.launcher3")
        assertEquals(
            DnsTrafficClassification.BACKGROUND,
            launcher.observe("firebaseinstallations.googleapis.com").classification,
        )
    }

    @Test
    fun telemetryOnlyTrafficInChromeIsNotPromotedToBrowsing() {
        val harness = harness("com.android.chrome")
        val telemetry = harness.observe("firebaseinstallations.googleapis.com")
        assertEquals(DnsTrafficClassification.BACKGROUND, telemetry.classification)
        assertNull(telemetry.site)
    }

    @Test
    fun periodicAndStaleBrowserTrafficRemainConservative() {
        val periodic = harness("com.android.chrome")
        repeat(3) {
            periodic.observe("poll.example.com")
            periodic.advance(10_000L)
        }
        assertEquals(
            DnsTrafficClassification.BACKGROUND,
            periodic.observe("poll.example.com").classification,
        )

        val stale = harness("com.android.chrome", snapshotAgeMs = 2_001L)
        val result = stale.observe("example.com")
        assertEquals(DnsTrafficClassification.UNKNOWN, result.classification)
        assertFalse(result.foregroundIsBrowser)
    }

    @Test
    fun clusteringCombinesRelatedQueriesButNotDuplicatesOrDistantQueries() {
        val harness = harness("com.android.chrome")
        harness.observe("example.com")
        harness.advance(100)
        assertEquals(2, harness.observe("www.example.com").dnsQueryCount)
        harness.advance(100)
        // Retransmission keeps the same unique hostname count and cannot make
        // an additional browsing activity by itself.
        assertEquals(2, harness.observe("www.example.com").dnsQueryCount)
        harness.advance(BrowserAwareDnsClassifier.CLUSTER_WINDOW_MS + 1)
        val separate = harness.observe("unrelated.example.net")
        assertEquals(1, separate.dnsQueryCount)
        assertEquals(DnsTrafficClassification.UNKNOWN, separate.classification)
    }

    @Test
    fun unrelatedCdnBurstWithoutBrowserIsNotConfirmedBrowsing() {
        val harness = harness(null)
        harness.observe("cdn.example.net")
        harness.advance(100)
        val result = harness.observe("assets.example.net")
        assertEquals(DnsTrafficClassification.UNKNOWN, result.classification)
        assertNull(result.site)

        // Usage Access unavailable has no foreground snapshot: classification
        // degrades to unknown even for a normally strong telemetry signal.
        assertEquals(
            DnsTrafficClassification.UNKNOWN,
            harness.observe("firebaseinstallations.googleapis.com").classification,
        )
    }

    private fun snapshot(
        packageName: String,
        observedAtElapsed: Long,
    ) = ForegroundAppSnapshot(
        packageName = packageName,
        observedAtElapsedRealtimeMs = observedAtElapsed,
        observedAtWallClockMs = 1_000_000L,
    )

    private fun harness(
        packageName: String?,
        snapshotAgeMs: Long = 0L,
    ): ClassifierHarness = ClassifierHarness(packageName, snapshotAgeMs)

    private class ClassifierHarness(
        private val packageName: String?,
        private val snapshotAgeMs: Long,
    ) {
        private var elapsed = 10_000L
        private var wall = 1_000_000L
        private var foreground = packageName?.let {
            ForegroundAppSnapshot(
                packageName = it,
                observedAtElapsedRealtimeMs = elapsed - snapshotAgeMs,
                observedAtWallClockMs = wall - snapshotAgeMs,
            )
        }
        private val classifier = BrowserAwareDnsClassifier(
            foregroundSnapshot = { foreground },
            nowElapsedRealtimeMs = { elapsed },
            nowWallClockMs = { wall },
        )

        fun advance(ms: Long) {
            elapsed += ms
            wall += ms
            // A running tracker refreshes its observation timestamp every
            // poll. Only the explicit stale test freezes the old snapshot.
            if (packageName != null && snapshotAgeMs == 0L) {
                foreground = ForegroundAppSnapshot(
                    packageName = packageName,
                    observedAtElapsedRealtimeMs = elapsed,
                    observedAtWallClockMs = wall,
                )
            }
        }

        fun observe(hostname: String): BrowserAwareDnsMetadata =
            requireNotNull(classifier.observe(hostname))
    }
}
