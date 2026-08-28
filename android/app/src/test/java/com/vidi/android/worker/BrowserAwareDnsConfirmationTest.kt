package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Test

class BrowserAwareDnsConfirmationTest {
    @Test
    fun longOpenBrowserExportsRecentConfirmationTimestamp() {
        var elapsed = 120_000L
        var wall = 2_000_000L
        val snapshot = ForegroundAppSnapshot(
            packageName = "com.android.chrome",
            transitionObservedAtElapsedRealtimeMs = 0L,
            transitionObservedAtWallClockMs = wall - 120_000L,
            confirmedAtElapsedRealtimeMs = elapsed,
            confirmedAtWallClockMs = wall,
        )
        val classifier = BrowserAwareDnsClassifier(
            foregroundSnapshot = { snapshot },
            nowElapsedRealtimeMs = { elapsed },
            nowWallClockMs = { wall },
        )

        classifier.observe("reddit.com")
        elapsed += 100L
        wall += 100L
        val browsing = classifier.observe("www.reddit.com")

        assertNotNull(browsing)
        assertEquals(DnsTrafficClassification.BROWSING, browsing?.classification)
        assertEquals(2_000_000L, browsing?.foregroundObservedAtWallClockMs)
        assertEquals(2_000_000L, browsing?.clusterStartedAtWallClockMs)
    }
}
