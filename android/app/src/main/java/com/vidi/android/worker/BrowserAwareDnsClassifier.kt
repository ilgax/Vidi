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
 * Small, explicit aliases for registrable domains that are commonly supporting
 * infrastructure for a canonical site. An alias can strengthen an established
 * canonical navigation cluster, but it never establishes browsing by itself.
 */
internal object DnsSiteSupportAliases {
    private val supportRootToSite = mapOf(
        "redditstatic.com" to "reddit.com",
        "redd.it" to "reddit.com",
        "ytimg.com" to "youtube.com",
        "googlevideo.com" to "youtube.com",
    )

    fun siteFor(registrableDomain: String?): String? =
        registrableDomain?.let(supportRootToSite::get)
}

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
                label.isEmpty() || label.length > 63 || !hostnameLabel.matches(label)
            }
        ) return null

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

internal class BrowserAwareDnsClassifier(
    private val foregroundSnapshot: () -> ForegroundAppSnapshot?,
    private val nowElapsedRealtimeMs: () -> Long,
    private val nowWallClockMs: () -> Long,
) {
    companion object {
        const val FOREGROUND_CORRELATION_WINDOW_MS = 2_000L
        const val CLUSTER_WINDOW_MS = 4_000L
        const val CLUSTER_MAX_IDLE_GAP_MS = 1_500L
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
        // Bounded diagnostic membership. These never directly determine
        // teacher-visible browsing confidence.
        val hostnames: LinkedHashSet<String> = linkedSetOf(),
        val rootDomains: LinkedHashSet<String> = linkedSetOf(),
        // Only domains attributable to the established navigation site are
        // allowed to contribute browsing evidence.
        val evidenceHostnames: LinkedHashSet<String> = linkedSetOf(),
        val evidenceRootDomains: LinkedHashSet<String> = linkedSetOf(),
        var navigationRootDomain: String? = null,
    )

    private data class ClusterObservation(
        val cluster: Cluster,
        val belongsToNavigation: Boolean,
    )

    private data class HostHistory(
        val timestamps: ArrayDeque<Long> = ArrayDeque(),
        var lastUsedAtElapsedRealtimeMs: Long,
    )

    private val stateLock = Any()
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
        val freshForeground = foregroundSnapshot().freshForDnsAt(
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

        val clusterObservation = if (browserForeground && packageName != null) {
            clusterFor(packageName, domain, nowElapsed, nowWall)
        } else {
            activeCluster = null
            null
        }
        val cluster = clusterObservation?.cluster
        val belongsToNavigation = clusterObservation?.belongsToNavigation == true

        val negativeSignal = DnsBackgroundHostnameSignals.isKnownBackground(domain.hostname)
        var score = 0
        if (browserForeground) score += 5
        if (freshForeground != null && !browserForeground) score -= 4
        if (cluster?.navigationRootDomain != null) score += 2
        if ((cluster?.evidenceHostnames?.size ?: 0) >= 2) score += 1
        if ((cluster?.evidenceRootDomains?.size ?: 0) >= 2) score += 1
        if (negativeSignal) score -= 6
        else if (DnsBackgroundHostnameSignals.isApiLike(domain.hostname)) score -= 1
        if (periodic) score -= 4

        val classification = when {
            freshForeground == null -> DnsTrafficClassification.UNKNOWN
            browserForeground && belongsToNavigation && !negativeSignal && !periodic &&
                cluster?.navigationRootDomain != null &&
                cluster.evidenceHostnames.size >= 2 && score >= BROWSING_THRESHOLD ->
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
            // Server metadata should describe the most recent successful
            // foreground confirmation, not pretend it was a new transition.
            foregroundObservedAtWallClockMs = freshForeground?.confirmedAtWallClockMs,
            foregroundIsBrowser = browserForeground,
            clusterStartedAtWallClockMs = cluster?.startedAtWallClockMs,
            dnsQueryCount = cluster?.evidenceHostnames?.size ?: 1,
        )
    }

    private fun clusterFor(
        browserPackage: String,
        domain: DnsDomainNormalizer.NormalizedDomain,
        nowElapsed: Long,
        nowWall: Long,
    ): ClusterObservation {
        val current = activeCluster
        val rawNavigationRoot = navigationRootFor(domain)
        val supportingSite = DnsSiteSupportAliases.siteFor(domain.registrableDomain)
        // A known support root can strengthen an established canonical site,
        // but cannot establish navigation on its own.
        val navigationRoot = rawNavigationRoot.takeIf { supportingSite == null }
        val withinIdleGap = current != null &&
            nowElapsed - current.latestAtElapsedRealtimeMs in 0..CLUSTER_MAX_IDLE_GAP_MS
        val withinLifetime = current != null &&
            nowElapsed - current.startedAtElapsedRealtimeMs in 0..CLUSTER_WINDOW_MS
        val startsDifferentNavigation = when {
            current?.navigationRootDomain == null -> false
            supportingSite != null -> supportingSite != current.navigationRootDomain
            navigationRoot != null -> navigationRoot != current.navigationRootDomain
            else -> false
        }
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

        // Establish the canonical navigation only from a bare registrable root
        // or www.<root>. Pre-navigation support/CDN traffic is diagnostic only.
        if (cluster.navigationRootDomain == null && navigationRoot != null) {
            cluster.navigationRootDomain = navigationRoot
        }

        val root = domain.registrableDomain
        val belongsToNavigation = cluster.navigationRootDomain?.let { site ->
            root == site || supportingSite == site
        } == true

        // Keep all observation sets bounded for diagnostics, but use separate
        // evidence sets for classification. An unrelated cross-root query can
        // neither confirm a site nor inherit a previously confirmed site label.
        if (domain.hostname in cluster.hostnames || cluster.hostnames.size < MAX_CLUSTER_HOSTNAMES) {
            cluster.hostnames += domain.hostname
        }
        root?.let {
            if (it in cluster.rootDomains || cluster.rootDomains.size < MAX_CLUSTER_ROOT_DOMAINS) {
                cluster.rootDomains += it
            }
        }

        if (belongsToNavigation) {
            cluster.latestAtElapsedRealtimeMs = nowElapsed
            if (domain.hostname in cluster.evidenceHostnames ||
                cluster.evidenceHostnames.size < MAX_CLUSTER_HOSTNAMES
            ) {
                cluster.evidenceHostnames += domain.hostname
            }
            root?.let {
                if (it in cluster.evidenceRootDomains ||
                    cluster.evidenceRootDomains.size < MAX_CLUSTER_ROOT_DOMAINS
                ) {
                    cluster.evidenceRootDomains += it
                }
            }
        } else if (cluster.navigationRootDomain == null) {
            // Before a navigation root exists, bounded diagnostic observations
            // may keep the tentative cluster contiguous without becoming
            // browsing evidence.
            cluster.latestAtElapsedRealtimeMs = nowElapsed
        }

        return ClusterObservation(cluster, belongsToNavigation)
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
