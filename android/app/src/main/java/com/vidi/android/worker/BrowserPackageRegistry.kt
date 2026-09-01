package com.vidi.android.worker

import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.net.Uri
import android.util.Log

/**
 * Classifies foreground packages using generic web capability with a small
 * compatibility fallback for devices that expose browser capability unevenly.
 */
internal class BrowserPackageRegistry(
    private val discoverBrowserPackages: () -> Iterable<String>,
    compatibilityPackages: Set<String> = FALLBACK_BROWSER_PACKAGES,
    private val logWarning: (String, String, Throwable) -> Unit =
        { tag, message, exception -> Log.w(tag, message, exception) },
) {
    constructor(packageManager: PackageManager) : this(
        discoverBrowserPackages = BrowserPackageDiscovery(packageManager)::discover,
    )

    companion object {
        /**
         * Compatibility fallback for browsers/OEM builds that do not expose
         * generic browser capability reliably.
         */
        internal val FALLBACK_BROWSER_PACKAGES: Set<String> = setOf(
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

        /** Package changes that can affect browser-capability discovery. */
        internal fun browserPackageChangeActions(): Set<String> = setOf(
            Intent.ACTION_PACKAGE_ADDED,
            Intent.ACTION_PACKAGE_CHANGED,
            Intent.ACTION_PACKAGE_REMOVED,
            Intent.ACTION_PACKAGE_REPLACED,
        )

        internal fun shouldRefreshBrowserPackages(
            action: String?,
            dataScheme: String?,
        ): Boolean = action in browserPackageChangeActions() && dataScheme == "package"
    }

    private val fallbackPackages = compatibilityPackages.toSet()

    @Volatile
    private var discoveredPackages: Set<String> = emptySet()

    private val refreshLock = Any()

    /** A hot-path lookup with no PackageManager work or shared-set mutation. */
    fun isBrowser(packageName: String?): Boolean =
        packageName != null &&
            (packageName in discoveredPackages || packageName in fallbackPackages)

    internal fun discoveredPackagesForTest(): Set<String> = discoveredPackages

    /** Refreshes the immutable dynamic snapshot outside the DNS observation path. */
    fun refresh() {
        synchronized(refreshLock) {
            val refreshedPackages = try {
                discoverBrowserPackages()
                    .asSequence()
                    .filter(String::isNotBlank)
                    .toSet()
            } catch (exception: Exception) {
                logWarning(
                    "BrowserPackageRegistry",
                    "Browser package discovery failed; preserving the cached snapshot",
                    exception,
                )
                return@synchronized
            }
            discoveredPackages = refreshedPackages
        }
    }
}

internal fun browserPackageIntentFilter(): IntentFilter = IntentFilter().apply {
    BrowserPackageRegistry.browserPackageChangeActions().forEach(::addAction)
    addDataScheme("package")
}

/** Keeps package-change filtering testable without constructing Android framework objects. */
internal class BrowserPackageRefreshCoordinator(
    private val scheduleRefresh: () -> Unit,
) {
    fun onPackageChange(action: String?, dataScheme: String?) {
        if (BrowserPackageRegistry.shouldRefreshBrowserPackages(action, dataScheme)) {
            scheduleRefresh()
        }
    }
}

/**
 * Android App Links allow many non-browser apps to resolve HTTPS URLs. Browser
 * discovery therefore requires both generic HTTP and HTTPS ACTION_VIEW
 * capability with CATEGORY_BROWSABLE rather than matching a single App Link.
 */
internal data class BrowserDiscoveryProbe(
    val scheme: String,
    val action: String = Intent.ACTION_VIEW,
    val category: String = Intent.CATEGORY_BROWSABLE,
    val host: String = "vidi-browser-probe.invalid",
    val flags: Long = PackageManager.MATCH_ALL.toLong(),
) {
    val uri: String
        get() = "$scheme://$host/"

    fun toIntent(): Intent = Intent(action, Uri.parse(uri)).apply {
        addCategory(category)
    }
}

internal fun browserDiscoveryProbes(): List<BrowserDiscoveryProbe> = listOf(
    BrowserDiscoveryProbe(scheme = "http"),
    BrowserDiscoveryProbe(scheme = "https"),
)

/** Intersects independent capability results so one App Link cannot qualify. */
internal fun discoverBrowserPackages(
    query: (BrowserDiscoveryProbe) -> Iterable<String>,
): Set<String> = browserDiscoveryProbes()
    .map { probe -> query(probe).filter(String::isNotBlank).toSet() }
    .reduceOrNull { intersection, packages -> intersection intersect packages }
    ?: emptySet()

/** Small seam that lets discovery strategy tests avoid a real installed-app ecosystem. */
internal class BrowserPackageDiscovery(
    private val queryIntentActivities: (BrowserDiscoveryProbe) -> Iterable<String>,
) {
    constructor(packageManager: PackageManager) : this(
        queryIntentActivities = { probe ->
            packageManager.queryIntentActivities(
                probe.toIntent(),
                PackageManager.ResolveInfoFlags.of(probe.flags),
            ).asSequence()
                .mapNotNull { it.activityInfo?.packageName }
                .filter(String::isNotBlank)
                .toList()
        },
    )

    fun discover(): Set<String> = discoverBrowserPackages(queryIntentActivities)
}
