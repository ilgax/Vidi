package com.vidi.android.worker

/**
 * Decides which packages are excluded from the Vidi VPN tunnel. Excluded
 * apps resolve DNS directly (unblocked and unlogged) for both IPv4 and
 * IPv6. Vidi itself is always excluded so its own traffic never enters the
 * tunnel; when stealth mode is active, the user-selected hidden apps are
 * excluded too.
 */
internal object StealthVpnPolicy {
    fun builderExclusions(
        stealthActive: Boolean,
        hiddenPackages: Set<String>,
        selfPackage: String,
    ): Set<String> = buildSet {
        add(selfPackage)
        if (stealthActive) {
            hiddenPackages.filterTo(this) { it.isNotBlank() && it != selfPackage }
        }
    }
}
