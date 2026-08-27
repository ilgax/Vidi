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
    private const val MAX_CACHE_ENTRIES = 1_024
    private val hostnameLabel = Regex("[a-z0-9](?:[a-z0-9-]*[a-z0-9])?")
    private val cacheLock = Any()
    private val cache = java.util.LinkedHashMap<String, NormalizedDomain?>(
        MAX_CACHE_ENTRIES,
        0.75f,
        true,
    )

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
                    !hostnameLabel.matches(label)
            }
        ) {
            return null
        }

        synchronized(cacheLock) {
            if (cache.containsKey(hostname)) return cache[hostname]
        }
        val domain = runCatching { InternetDomainName.from(hostname) }.getOrNull() ?: return null
        val registrable = runCatching {
            if (domain.isUnderPublicSuffix) domain.topPrivateDomain().toString() else null
        }.getOrNull()
        val normalized = NormalizedDomain(hostname, registrable)
        synchronized(cacheLock) {
            cache[hostname] = normalized
            while (cache.size > MAX_CACHE_ENTRIES) {
                cache.entries.iterator().next().also { cache.remove(it.key) }
            }
        }
        return normalized
    }

    internal fun cacheSizeForTest(): Int = synchronized(cacheLock) { cache.size }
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
        /** Maximum absolute cluster lifetime, not an idle timeout. */
        const val CLUSTER_WINDOW_MS = 4_000L
        const val CLUSTER_MAX_IDLE_GAP_MS = 1_500L
        private const val DIFFERENT_ROOT_BOUNDARY_GAP_MS = 750L
        const val MAX_CLUSTER_HOSTNAMES = 32
        const val MAX_CLUSTER_ROOT_DOMAINS = 16
        const val MAX_TRACKED_HOSTS = 512
        const val HISTORY_IDLE_TTL_MS = 5 * 60_000L
        private const val MAX_HISTORY_PER_HOST = 5
        private const val PERIODIC_MIN_INTERVAL_MS = 5_000L
        private const val PERIODIC_MAX_INTERVAL_MS = 120_000L
        private const val HISTORY_PRUNE_INTERVAL_MS = 30_000L
        private const val BROWSING_THRESHOLD = 8
    }

    private data class Cluster(
        val browserPackage: String,
        val startedAtWallClockMs: Long,
        val startedAtElapsedRealtimeMs: Long,
        var latestAtElapsedRealtimeMs: Long,
        val hostnames: LinkedHashSet<String> = linkedSetOf(),
        val rootDomains: LinkedHashSet<String> = linkedSetOf(),
        var navigationRootDomain: String? = null,
    )

    private data class HostHistory(
        val timestamps: ArrayDeque<Long> = ArrayDeque(),
        var lastUsedAtElapsedRealtimeMs: Long,
    )

    private val stateLock = Any()
    // Access-ordered so defensive capacity eviction removes the least-recently
    // used hostname without an O(N) scan on every DNS observation.
    private val queryHistoryByHostname = java.util.LinkedHashMap<String, HostHistory>(
        MAX_TRACKED_HOSTS,
        0.75f,
        true,
    )
    private var activeCluster: Cluster? = null
    private var lastHistoryPruneAtElapsedRealtimeMs = 0L

    fun observe(rawHostname: String?): BrowserAwareDnsMetadata? {
        val domain = DnsDomainNormalizer.normalize(rawHostname) ?: return null
        val nowElapsed = nowElapsedRealtimeMs()
        val nowWall = nowWallClockMs()
        val freshForeground = foregroundSnapshot().freshAt(
            nowElapsedRealtimeMs = nowElapsed,
            maxAgeMs = FOREGROUND_CORRELATION_WINDOW_MS,
        )
        return synchronized(stateLock) {
            observeNormalized(domain, nowElapsed, nowWall, freshForeground)
        }
    }

    private fun observeNormalized(
        domain: DnsDomainNormalizer.NormalizedDomain,
        nowElapsed: Long,
        nowWall: Long,
        freshForeground: ForegroundAppSnapshot?,
    ): BrowserAwareDnsMetadata {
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
        val navigationRoot = navigationRootFor(domain)
        val withinIdleGap = current != null &&
            nowElapsed - current.latestAtElapsedRealtimeMs in 0..CLUSTER_MAX_IDLE_GAP_MS
        val withinLifetime = current != null &&
            nowElapsed - current.startedAtElapsedRealtimeMs in 0..CLUSTER_WINDOW_MS
        // A new bare/www navigation root is a strong enough boundary to
        // avoid attributing google.com or youtube.com to an earlier reddit
        // cluster. Supporting CDN domains do not trigger this split.
        val startsDifferentNavigation = current != null && navigationRoot != null &&
            current.navigationRootDomain != null &&
            navigationRoot != current.navigationRootDomain &&
            (domain.hostname == "www.$navigationRoot" ||
                nowElapsed - current.latestAtElapsedRealtimeMs > DIFFERENT_ROOT_BOUNDARY_GAP_MS)
        val cluster = if (current != null && current.browserPackage == browserPackage &&
            withinIdleGap && withinLifetime && !startsDifferentNavigation
        ) {
            current
        } else {
            Cluster(
                browserPackage = browserPackage,
                startedAtWallClockMs = nowWall,
                startedAtElapsedRealtimeMs = nowElapsed,
                latestAtElapsedRealtimeMs = nowElapsed,
            ).also { activeCluster = it }
        }
        cluster.latestAtElapsedRealtimeMs = nowElapsed
        if (domain.hostname in cluster.hostnames || cluster.hostnames.size < MAX_CLUSTER_HOSTNAMES) {
            cluster.hostnames += domain.hostname
        }
        domain.registrableDomain?.let { root ->
            if (root in cluster.rootDomains || cluster.rootDomains.size < MAX_CLUSTER_ROOT_DOMAINS) {
                cluster.rootDomains += root
            }
            if (navigationRoot == root && cluster.navigationRootDomain == null) {
                cluster.navigationRootDomain = navigationRoot
            }
        }
        return cluster
    }

    private fun remember(hostname: String, timestamp: Long) {
        pruneHistoryOccasionally(timestamp)
        val history = queryHistoryByHostname[hostname] ?: HostHistory(
            lastUsedAtElapsedRealtimeMs = timestamp,
        ).also {
            queryHistoryByHostname[hostname] = it
        }
        history.lastUsedAtElapsedRealtimeMs = timestamp
        history.timestamps.addLast(timestamp)
        while (history.timestamps.size > MAX_HISTORY_PER_HOST) history.timestamps.removeFirst()
        while (queryHistoryByHostname.size > MAX_TRACKED_HOSTS) {
            queryHistoryByHostname.entries.iterator().next().also { queryHistoryByHostname.remove(it.key) }
        }
    }

    private fun isPeriodic(hostname: String, now: Long): Boolean {
        val history = queryHistoryByHostname[hostname] ?: return false
        if (history.timestamps.size < 3) return false
        val samples = (history.timestamps.toList() + now).takeLast(4)
        val intervals = samples.zipWithNext { earlier, later -> later - earlier }
        if (intervals.any { it !in PERIODIC_MIN_INTERVAL_MS..PERIODIC_MAX_INTERVAL_MS }) return false
        val mean = intervals.average()
        val allowedDeviation = maxOf(1_000.0, mean * 0.2)
        return intervals.all { abs(it - mean) <= allowedDeviation }
    }

    private fun pruneHistoryOccasionally(nowElapsed: Long) {
        if (nowElapsed - lastHistoryPruneAtElapsedRealtimeMs < HISTORY_PRUNE_INTERVAL_MS) return
        lastHistoryPruneAtElapsedRealtimeMs = nowElapsed
        val iterator = queryHistoryByHostname.entries.iterator()
        while (iterator.hasNext()) {
            val (_, history) = iterator.next()
            if (nowElapsed - history.lastUsedAtElapsedRealtimeMs > HISTORY_IDLE_TTL_MS) {
                iterator.remove()
            }
        }
    }

    /** Bare and www hostnames are plausible human navigation roots; API/CDN hosts are not. */
    private fun navigationRootFor(domain: DnsDomainNormalizer.NormalizedDomain): String? {
        val root = domain.registrableDomain ?: return null
        return root.takeIf {
            domain.hostname == root || domain.hostname == "www.$root"
        }
    }

    internal fun trackedHostnameCountForTest(): Int = synchronized(stateLock) {
        queryHistoryByHostname.size
    }

    internal fun activeClusterSizeForTest(): Pair<Int, Int>? = synchronized(stateLock) {
        activeCluster?.let { it.hostnames.size to it.rootDomains.size }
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
