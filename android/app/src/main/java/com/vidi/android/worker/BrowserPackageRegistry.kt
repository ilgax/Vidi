package com.vidi.android.worker

import android.content.Intent
import android.content.IntentFilter
import android.content.pm.PackageManager
import android.util.Log

/**
 * Classifies foreground packages as browsers using Android's browser category
 * with a small compatibility fallback for devices that expose it unreliably.
 */
internal class BrowserPackageRegistry(
    private val discoverBrowserPackages: () -> Iterable<String>,
    compatibilityPackages: Set<String> = FALLBACK_BROWSER_PACKAGES,
    private val logWarning: (String, String, Throwable) -> Unit =
        { tag, message, exception -> Log.w(tag, message, exception) },
) {
    constructor(packageManager: PackageManager) : this(
        discoverBrowserPackages = { queryBrowserPackages(packageManager) },
    )

    companion object {
        /**
         * Compatibility fallback for browsers/OEM builds that do not expose
         * CATEGORY_APP_BROWSER reliably.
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

        /** Package changes that can affect browser-category discovery. */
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
            discoveredPackages = try {
                discoverBrowserPackages()
                    .asSequence()
                    .filter(String::isNotBlank)
                    .toSet()
            } catch (exception: Exception) {
                logWarning(
                    "BrowserPackageRegistry",
                    "Browser package discovery failed; using compatibility fallbacks",
                    exception,
                )
                emptySet()
            }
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
 * discovery therefore uses CATEGORY_APP_BROWSER rather than generic ACTION_VIEW
 * handlers.
 */
private fun queryBrowserPackages(packageManager: PackageManager): Set<String> {
    val browserIntent = Intent.makeMainSelectorActivity(
        Intent.ACTION_MAIN,
        Intent.CATEGORY_APP_BROWSER,
    )
    return packageManager.queryIntentActivities(
        browserIntent,
        PackageManager.ResolveInfoFlags.of(0L),
    ).asSequence()
        .mapNotNull { it.activityInfo?.packageName }
        .filter(String::isNotBlank)
        .toSet()
}
