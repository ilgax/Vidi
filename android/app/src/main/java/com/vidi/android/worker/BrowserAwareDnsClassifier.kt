package com.vidi.android.worker

import com.google.common.net.InternetDomainName
import org.xbill.DNS.Message
import java.util.ArrayDeque
import java.util.Locale
import kotlin.math.abs
import kotlin.math.roundToInt

/** A small, auditable registry. Add browser package names here, not at call sites. */
internal object AndroidBrowserPackages {
    private val knownPackages = setOf(
        "com.android.chrome",
        "com.chrome.beta",
        "com.chrome.dev",
        "com.chrome.canary",
        "org.mozilla.firefox",
        "org.mozilla.firefox_beta",
        "com.microsoft.emmx",
        "com.brave.browser",
        "com.sec.android.app.sbrowser",
    )

    fun isBrowser(packageName: String?): Boolean = packageName in knownPackages
}

/**
 * DNS hostname normalization is intentionally separate from packet routing:
 * an invalid name never affects DNS resolution or protection. Guava's
 * public-suffix-aware InternetDomainName avoids a naive last-two-label rule.
 */
internal object DnsDomainNormalizer {
    internal data class NormalizedDomain(
        val hostname: String,
        val registrableDomain: String?,
    )

    fun normalize(rawHostname: String?): NormalizedDomain? {
        val hostname = rawHostname
            ?.trim()
            ?.lowercase(Locale.US)
            ?.trimEnd('.')
            ?.takeIf { it.isNotEmpty() && it.length <= 253 }
            ?: return null
        if (hostname.split('.').any { label ->
                label.isEmpty() || label.length > 63 ||
                    !label.matches(Regex("[a-z0-9](?:[a-z0-9-]*[a-z0-9])?"))
            }
        ) {
            return null
        }
        val domain = runCatching { InternetDomainName.from(hostname) }.getOrNull() ?: return null
        val registrable = runCatching {
            if (domain.isUnderPublicSuffix) domain.topPrivateDomain().toString() else null
        }.getOrNull()
        return NormalizedDomain(hostname, registrable)
    }
}

/** Extracts only the DNS question hostname; it never examines response or application payloads. */
internal object DnsQuestionNameExtractor {
    fun hostnameFromQuery(payload: ByteArray): String? = runCatching {
        Message(payload).question?.name?.toString()
    }.getOrNull()
}

internal enum class DnsTrafficClassification(val wireValue: String) {
    BROWSING("browsing"),
    BACKGROUND("background"),
    UNKNOWN("unknown"),
}

/** Metadata emitted only from a normal authenticated DNS query. */
internal data class BrowserAwareDnsMetadata(
    val classification: DnsTrafficClassification,
    val confidence: Double,
    val hostname: String,
    val registrableDomain: String?,
    val site: String?,
    val foregroundPackage: String?,
    val foregroundObservedAtWallClockMs: Long?,
    val foregroundIsBrowser: Boolean,
    val clusterStartedAtWallClockMs: Long?,
    val dnsQueryCount: Int,
)

/**
 * Conservative, local-only DNS correlation. It never reads HTTP, TLS, URLs,
 * browser history, or Android accessibility data. A browsing result requires
 * a fresh recognized browser observation plus a multi-query burst and a
 * plausible navigation root; DNS alone cannot yield a browsing result.
 */
internal class BrowserAwareDnsClassifier(
    private val foregroundSnapshot: () -> ForegroundAppSnapshot?,
    private val nowElapsedRealtimeMs: () -> Long,
    private val nowWallClockMs: () -> Long,
) {
    companion object {
        const val FOREGROUND_CORRELATION_WINDOW_MS = 2_000L
        const val CLUSTER_WINDOW_MS = 4_000L
        private const val MAX_HISTORY_PER_HOST = 5
        private const val PERIODIC_MIN_INTERVAL_MS = 5_000L
        private const val PERIODIC_MAX_INTERVAL_MS = 120_000L
        private const val BROWSING_THRESHOLD = 8
    }

    private data class Cluster(
        val browserPackage: String,
        val startedAtWallClockMs: Long,
        var latestAtElapsedRealtimeMs: Long,
        val hostnames: LinkedHashSet<String> = linkedSetOf(),
        val rootDomains: LinkedHashSet<String> = linkedSetOf(),
        var navigationRootDomain: String? = null,
    )

    private val queryHistoryByHostname = mutableMapOf<String, ArrayDeque<Long>>()
    private var activeCluster: Cluster? = null

    @Synchronized
    fun observe(rawHostname: String?): BrowserAwareDnsMetadata? {
        val domain = DnsDomainNormalizer.normalize(rawHostname) ?: return null
        val nowElapsed = nowElapsedRealtimeMs()
        val nowWall = nowWallClockMs()
        val freshForeground = foregroundSnapshot().freshAt(
            nowElapsedRealtimeMs = nowElapsed,
            maxAgeMs = FOREGROUND_CORRELATION_WINDOW_MS,
        )
        val packageName = freshForeground?.packageName
        val browserForeground = AndroidBrowserPackages.isBrowser(packageName)
        val periodic = isPeriodic(domain.hostname, nowElapsed)
        remember(domain.hostname, nowElapsed)

        val cluster = if (browserForeground && packageName != null) {
            clusterFor(packageName, domain, nowElapsed, nowWall)
        } else {
            activeCluster = null
            null
        }

        val negativeSignal = DnsBackgroundHostnameSignals.isKnownBackground(domain.hostname)
        var score = 0
        if (browserForeground) score += 5
        if (freshForeground != null && !browserForeground) score -= 4
        if (cluster?.navigationRootDomain != null) score += 2
        if ((cluster?.hostnames?.size ?: 0) >= 2) score += 1
        if ((cluster?.rootDomains?.size ?: 0) >= 2) score += 1
        if (negativeSignal) score -= 6
        else if (DnsBackgroundHostnameSignals.isApiLike(domain.hostname)) score -= 1
        if (periodic) score -= 4

        // High-confidence browsing requires every one of the primary safety
        // conditions. A browser in the foreground by itself is never enough.
        val classification = when {
            // Usage Access unavailable (or an aged-out tracker snapshot) is
            // deliberately a full classification downgrade. Even a familiar
            // telemetry hostname is not promoted to a background/app verdict
            // without a current foreground observation.
            freshForeground == null -> DnsTrafficClassification.UNKNOWN
            browserForeground && !negativeSignal && !periodic &&
                cluster?.navigationRootDomain != null &&
                cluster.hostnames.size >= 2 && score >= BROWSING_THRESHOLD ->
                DnsTrafficClassification.BROWSING
            negativeSignal || periodic || !browserForeground ->
                DnsTrafficClassification.BACKGROUND
            else -> DnsTrafficClassification.UNKNOWN
        }
        val confidence = when (classification) {
            DnsTrafficClassification.BROWSING -> (score.coerceIn(0, 10) / 10.0)
            DnsTrafficClassification.BACKGROUND -> ((-score).coerceIn(4, 10) / 10.0)
            DnsTrafficClassification.UNKNOWN -> 0.0
        }

        return BrowserAwareDnsMetadata(
            classification = classification,
            confidence = confidence,
            hostname = domain.hostname,
            registrableDomain = domain.registrableDomain,
            site = cluster?.navigationRootDomain.takeIf {
                classification == DnsTrafficClassification.BROWSING
            },
            foregroundPackage = packageName,
            foregroundObservedAtWallClockMs = freshForeground?.observedAtWallClockMs,
            foregroundIsBrowser = browserForeground,
            clusterStartedAtWallClockMs = cluster?.startedAtWallClockMs,
            dnsQueryCount = cluster?.hostnames?.size ?: 1,
        )
    }

    private fun clusterFor(
        browserPackage: String,
        domain: DnsDomainNormalizer.NormalizedDomain,
        nowElapsed: Long,
        nowWall: Long,
    ): Cluster {
        val current = activeCluster
        val cluster = if (current != null && current.browserPackage == browserPackage &&
            nowElapsed - current.latestAtElapsedRealtimeMs in 0..CLUSTER_WINDOW_MS
        ) {
            current
        } else {
            Cluster(
                browserPackage = browserPackage,
                startedAtWallClockMs = nowWall,
                latestAtElapsedRealtimeMs = nowElapsed,
            ).also { activeCluster = it }
        }
        cluster.latestAtElapsedRealtimeMs = nowElapsed
        cluster.hostnames += domain.hostname
        domain.registrableDomain?.let { root ->
            cluster.rootDomains += root
            if (domain.hostname == root && cluster.navigationRootDomain == null) {
                cluster.navigationRootDomain = root
            }
        }
        return cluster
    }

    private fun remember(hostname: String, timestamp: Long) {
        val history = queryHistoryByHostname.getOrPut(hostname) { ArrayDeque() }
        history.addLast(timestamp)
        while (history.size > MAX_HISTORY_PER_HOST) history.removeFirst()
    }

    private fun isPeriodic(hostname: String, now: Long): Boolean {
        val history = queryHistoryByHostname[hostname] ?: return false
        if (history.size < 3) return false
        val samples = (history.toList() + now).takeLast(4)
        val intervals = samples.zipWithNext { earlier, later -> later - earlier }
        if (intervals.any { it !in PERIODIC_MIN_INTERVAL_MS..PERIODIC_MAX_INTERVAL_MS }) return false
        val mean = intervals.average()
        val allowedDeviation = maxOf(1_000.0, mean * 0.2)
        return intervals.all { abs(it - mean) <= allowedDeviation }
    }
}

/** Deliberately small, high-signal hostname registry; prefixes are weak only. */
internal object DnsBackgroundHostnameSignals {
    private val knownSuffixes = setOf(
        "firebaseinstallations.googleapis.com",
        "firebase.googleapis.com",
        "fcm.googleapis.com",
        "mtalk.google.com",
        "app-measurement.com",
        "google-analytics.com",
        "analytics.google.com",
        "crashlytics.com",
        "sentry.io",
        "api.segment.io",
        "api.amplitude.com",
        "api.mixpanel.com",
    )

    fun isKnownBackground(hostname: String): Boolean =
        knownSuffixes.any { hostname == it || hostname.endsWith(".$it") }

    fun isApiLike(hostname: String): Boolean = hostname.startsWith("api.") || hostname.startsWith("graph.")
}

internal fun BrowserAwareDnsMetadata.confidencePercent(): Int =
    (confidence.coerceIn(0.0, 1.0) * 100).roundToInt()
