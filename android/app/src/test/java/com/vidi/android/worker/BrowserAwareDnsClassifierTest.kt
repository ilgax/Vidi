package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class BrowserAwareDnsClassifierTest {
    @Test
    fun recognizedFallbackBrowserPackagesRemainInDedicatedRegistry() {
        val registry = BrowserPackageRegistry(
            discoverBrowserPackages = { emptyList<String>() },
        )

        registry.refresh()

        assertTrue(registry.isBrowser("com.android.chrome"))
        assertTrue(registry.isBrowser("org.mozilla.firefox"))
        assertTrue(registry.isBrowser("com.brave.browser"))
        assertFalse(registry.isBrowser("com.instagram.android"))
        assertFalse(registry.isBrowser("com.example.unknown"))
        assertFalse(registry.isBrowser(null))
    }

    @Test
    fun dynamicallyDiscoveredBrowserUsesTheExistingClassifierSemantics() {
        val registry = BrowserPackageRegistry(
            discoverBrowserPackages = { listOf("com.vivaldi.browser") },
        )
        registry.refresh()
        val harness = harness("com.vivaldi.browser", isBrowserPackage = registry::isBrowser)

        assertEquals(DnsTrafficClassification.UNKNOWN, harness.observe("reddit.com").classification)
        harness.advance(100)
        assertEquals(DnsTrafficClassification.BROWSING, harness.observe("www.reddit.com").classification)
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
    fun freshForegroundSnapshotUsesConfirmationTimeAndDnsEligibility() {
        val chrome = snapshot("com.android.chrome", transitionAtElapsed = 1_000L, confirmedAtElapsed = 2_000L)
        assertEquals("com.android.chrome", chrome.freshForDnsAt(3_999L, 2_000L)?.packageName)
        assertNull(chrome.freshForDnsAt(4_001L, 2_000L))
        val statsOnly = chrome.copy(dnsCorrelationEligible = false)
        assertEquals("com.android.chrome", statsOnly.freshAt(2_000L, 2_000L)?.packageName)
        assertNull(statsOnly.freshForDnsAt(2_000L, 2_000L))
        assertNull((null as ForegroundAppSnapshot?).freshForDnsAt(1_000L, 2_000L))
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
    fun wwwNavigationRootsAreAcceptedButApiAndTelemetrySubdomainsAreNot() {
        val youtube = harness("com.android.chrome")
        assertEquals(DnsTrafficClassification.UNKNOWN, youtube.observe("www.youtube.com").classification)
        youtube.advance(100)
        val browsing = youtube.observe("i.ytimg.com")
        assertEquals(DnsTrafficClassification.BROWSING, browsing.classification)
        assertEquals("youtube.com", browsing.site)

        val api = harness("com.android.chrome")
        api.observe("api.reddit.com")
        api.advance(100)
        assertEquals(DnsTrafficClassification.UNKNOWN, api.observe("assets.reddit.com").classification)

        val telemetry = harness("com.android.chrome")
        telemetry.observe("telemetry.example.com")
        telemetry.advance(100)
        assertEquals(DnsTrafficClassification.UNKNOWN, telemetry.observe("assets.example.com").classification)
    }

    @Test
    fun browserCorrelationUsesSharedTrackerSnapshotWithoutAppBlockPolicy() {
        val harness = harness("com.android.chrome")
        harness.observe("example.com")
        harness.advance(100)
        assertEquals(
            DnsTrafficClassification.BROWSING,
            harness.observe("www.example.com").classification,
        )
    }

    @Test
    fun usageStatsOnlyBrowserSnapshotCannotProduceBrowsing() {
        val harness = harness("com.android.chrome", dnsCorrelationEligible = false)
        assertEquals(DnsTrafficClassification.UNKNOWN, harness.observe("reddit.com").classification)
        harness.advance(100)
        val result = harness.observe("www.reddit.com")
        assertEquals(DnsTrafficClassification.UNKNOWN, result.classification)
        assertNull(result.site)
        assertFalse(result.foregroundIsBrowser)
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
            periodic.confirmForeground()
        }
        assertEquals(
            DnsTrafficClassification.BACKGROUND,
            periodic.observe("poll.example.com").classification,
        )

        val stale = harness("com.android.chrome", confirmationAgeMs = 2_001L)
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
        assertEquals(2, harness.observe("www.example.com").dnsQueryCount)
        harness.advance(BrowserAwareDnsClassifier.CLUSTER_WINDOW_MS + 1)
        val separate = harness.observe("unrelated.example.net")
        assertEquals(1, separate.dnsQueryCount)
        assertEquals(DnsTrafficClassification.UNKNOWN, separate.classification)
    }

    @Test
    fun unrelatedCrossRootCannotConfirmNavigationOrInheritConfirmedSite() {
        val harness = harness("com.android.chrome")
        assertEquals(DnsTrafficClassification.UNKNOWN, harness.observe("reddit.com").classification)

        harness.advance(100)
        val unrelatedBeforeConfirmation = harness.observe("cdn.unrelated.net")
        assertEquals(DnsTrafficClassification.UNKNOWN, unrelatedBeforeConfirmation.classification)
        assertNull(unrelatedBeforeConfirmation.site)
        assertEquals(1, unrelatedBeforeConfirmation.dnsQueryCount)

        harness.advance(100)
        val reddit = harness.observe("www.reddit.com")
        assertEquals(DnsTrafficClassification.BROWSING, reddit.classification)
        assertEquals("reddit.com", reddit.site)
        assertEquals(2, reddit.dnsQueryCount)

        harness.advance(100)
        val unrelatedAfterConfirmation = harness.observe("assets.other-example.net")
        assertEquals(DnsTrafficClassification.UNKNOWN, unrelatedAfterConfirmation.classification)
        assertNull(unrelatedAfterConfirmation.site)
        assertEquals(2, unrelatedAfterConfirmation.dnsQueryCount)
    }

    @Test
    fun supportTrafficBeforeNavigationDoesNotSeedBrowsingEvidence() {
        val harness = harness("com.android.chrome")
        assertEquals(DnsTrafficClassification.UNKNOWN, harness.observe("redditstatic.com").classification)
        harness.advance(100)
        val root = harness.observe("reddit.com")
        assertEquals(DnsTrafficClassification.UNKNOWN, root.classification)
        assertNull(root.site)
        assertEquals(1, root.dnsQueryCount)

        harness.advance(100)
        val confirmed = harness.observe("www.reddit.com")
        assertEquals(DnsTrafficClassification.BROWSING, confirmed.classification)
        assertEquals("reddit.com", confirmed.site)
        assertEquals(2, confirmed.dnsQueryCount)
    }

    @Test
    fun clustersHaveAbsoluteLifetimeAndDoNotInheritLaterNavigationRoots() {
        val harness = harness("com.android.chrome")
        val first = harness.observe("reddit.com")
        repeat(4) {
            harness.advance(1_000L)
            harness.confirmForeground()
            harness.observe("static$it.redditstatic.com")
        }
        harness.advance(100)
        harness.confirmForeground()
        val google = harness.observe("www.google.com")

        assertEquals(DnsTrafficClassification.UNKNOWN, google.classification)
        assertEquals(1, google.dnsQueryCount)
        assertTrue(google.clusterStartedAtWallClockMs!! > first.clusterStartedAtWallClockMs!!)
        assertNull(google.site)
    }

    @Test
    fun rapidDifferentBareNavigationRootSplitsImmediately() {
        val harness = harness("com.android.chrome")
        harness.observe("reddit.com")
        harness.advance(100)
        assertEquals("reddit.com", harness.observe("www.reddit.com").site)

        harness.advance(100)
        val googleRoot = harness.observe("google.com")
        assertEquals(DnsTrafficClassification.UNKNOWN, googleRoot.classification)
        assertEquals(1, googleRoot.dnsQueryCount)
        assertNull(googleRoot.site)

        harness.advance(100)
        val google = harness.observe("www.google.com")
        assertEquals(DnsTrafficClassification.BROWSING, google.classification)
        assertEquals("google.com", google.site)
    }

    @Test
    fun supportingDomainsDoNotSplitNavigationCluster() {
        val harness = harness("com.android.chrome")
        harness.observe("reddit.com")
        harness.advance(100)
        val assets = harness.observe("redditstatic.com")
        assertEquals(DnsTrafficClassification.BROWSING, assets.classification)
        assertEquals("reddit.com", assets.site)
        assertEquals(2, assets.dnsQueryCount)
    }

    @Test
    fun clusterAndHistoryCollectionsRemainBoundedDuringLargeBursts() {
        val cluster = harness("com.android.chrome")
        cluster.observe("reddit.com")
        repeat(40) {
            cluster.advance(10)
            cluster.observe("asset$it.example$it.com")
        }
        val sizes = requireNotNull(cluster.classifier.activeClusterSizeForTest())
        assertEquals(BrowserAwareDnsClassifier.MAX_CLUSTER_HOSTNAMES, sizes.first)
        assertEquals(BrowserAwareDnsClassifier.MAX_CLUSTER_ROOT_DOMAINS, sizes.second)

        val history = harness(null)
        repeat(BrowserAwareDnsClassifier.MAX_TRACKED_HOSTS + 100) {
            history.observe("host$it.example.com")
        }
        assertEquals(BrowserAwareDnsClassifier.MAX_TRACKED_HOSTS, history.classifier.trackedHostnameCountForTest())
        history.advance(BrowserAwareDnsClassifier.HISTORY_IDLE_TTL_MS + 30_001L)
        history.observe("new.example.com")
        assertEquals(1, history.classifier.trackedHostnameCountForTest())
    }

    @Test
    fun largeObservationBurstIsDeterministicAndNormalizationCacheIsBounded() {
        val first = harness("com.android.chrome")
        val second = harness("com.android.chrome")
        repeat(1_100) {
            val hostname = "burst$it.example.com"
            assertEquals(first.observe(hostname).classification, second.observe(hostname).classification)
        }
        assertTrue(DnsDomainNormalizer.cacheSizeForTest() <= 1_024)
        assertTrue(first.classifier.trackedHostnameCountForTest() <= BrowserAwareDnsClassifier.MAX_TRACKED_HOSTS)
    }

    @Test
    fun unrelatedCdnBurstWithoutBrowserIsNotConfirmedBrowsing() {
        val harness = harness(null)
        harness.observe("cdn.example.net")
        harness.advance(100)
        val result = harness.observe("assets.example.net")
        assertEquals(DnsTrafficClassification.UNKNOWN, result.classification)
        assertNull(result.site)
        assertEquals(
            DnsTrafficClassification.UNKNOWN,
            harness.observe("firebaseinstallations.googleapis.com").classification,
        )
    }

    private fun snapshot(
        packageName: String,
        transitionAtElapsed: Long,
        confirmedAtElapsed: Long = transitionAtElapsed,
        dnsCorrelationEligible: Boolean = true,
    ) = ForegroundAppSnapshot(
        packageName = packageName,
        transitionObservedAtElapsedRealtimeMs = transitionAtElapsed,
        transitionObservedAtWallClockMs = 1_000_000L,
        confirmedAtElapsedRealtimeMs = confirmedAtElapsed,
        confirmedAtWallClockMs = 1_000_000L + (confirmedAtElapsed - transitionAtElapsed),
        dnsCorrelationEligible = dnsCorrelationEligible,
    )

    private fun harness(
        packageName: String?,
        confirmationAgeMs: Long = 0L,
        dnsCorrelationEligible: Boolean = true,
        isBrowserPackage: (String?) -> Boolean = { candidate ->
            candidate in BrowserPackageRegistry.FALLBACK_BROWSER_PACKAGES
        },
    ): ClassifierHarness = ClassifierHarness(
        packageName,
        confirmationAgeMs,
        dnsCorrelationEligible,
        isBrowserPackage,
    )

    private class ClassifierHarness(
        private val packageName: String?,
        private val confirmationAgeMs: Long,
        private val dnsCorrelationEligible: Boolean,
        private val isBrowserPackage: (String?) -> Boolean,
    ) {
        private var elapsed = 10_000L
        private var wall = 1_000_000L
        private var foreground = packageName?.let {
            ForegroundAppSnapshot(
                packageName = it,
                transitionObservedAtElapsedRealtimeMs = elapsed - confirmationAgeMs,
                transitionObservedAtWallClockMs = wall - confirmationAgeMs,
                confirmedAtElapsedRealtimeMs = elapsed - confirmationAgeMs,
                confirmedAtWallClockMs = wall - confirmationAgeMs,
                dnsCorrelationEligible = dnsCorrelationEligible,
            )
        }
        val classifier = BrowserAwareDnsClassifier(
            foregroundSnapshot = { foreground },
            nowElapsedRealtimeMs = { elapsed },
            nowWallClockMs = { wall },
            isBrowserPackage = isBrowserPackage,
        )

        fun advance(ms: Long) {
            elapsed += ms
            wall += ms
        }

        fun confirmForeground() {
            val current = foreground ?: return
            foreground = current.copy(
                confirmedAtElapsedRealtimeMs = elapsed,
                confirmedAtWallClockMs = wall,
            )
        }

        fun observe(hostname: String): BrowserAwareDnsMetadata =
            requireNotNull(classifier.observe(hostname))
    }
}
