package com.vidi.android.worker

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import android.util.Log

/**
 * Opaque handle to a fallback network. The Android implementation wraps
 * android.net.Network; JVM tests use a fake, so no Android framework class
 * is ever constructed on the tests' classpath.
 */
internal interface UnderlyingNetworkHandle {
    val displayName: String
}

internal class AndroidNetworkHandle(
    val network: Network,
) : UnderlyingNetworkHandle {
    override val displayName: String = network.toString()
}

/**
 * Source of the current usable physical (non-VPN) underlying network for
 * degraded DNS fallback. Implemented by [UnderlyingNetworkTracker] on
 * Android; faked in JVM tests.
 */
internal interface UnderlyingNetworkProvider {
    fun start()
    fun stop()
    fun onNetworkChanged()
    fun currentUnderlyingNetwork(): UnderlyingNetworkHandle?
    fun isValidUnderlying(handle: UnderlyingNetworkHandle): Boolean

    /**
     * Whether a validated PHYSICAL (non-VPN) network currently provides
     * Internet access. This is deliberately separate from fallback network
     * eligibility, which intentionally accepts unvalidated captive-portal
     * networks.
     */
    fun hasValidatedPhysicalInternet(): Boolean

    /**
     * Tells Android the current underlying network failed to reach the
     * Internet so it re-runs validation; a stale VALIDATED flag then drops
     * and the normal unvalidated-connectivity handling applies.
     */
    fun reportNoInternet() {}
}

/**
 * Tracks one usable PHYSICAL (non-VPN) underlying Network for degraded DNS
 * fallback.
 *
 * Selection rules (3E):
 *   - candidate must have NET_CAPABILITY_INTERNET
 *   - candidate must NOT have TRANSPORT_VPN (never fall back through Vidi's
 *     own virtual resolver — recursion guard, 3F)
 *   - does NOT require NET_CAPABILITY_VALIDATED, so captive-portal networks
 *     where Android DNS may still be needed for portal sign-in keep working
 *   - prefers the current default/usable network; on multiple candidates the
 *     latest reasonable active one wins
 *
 * The tracker only stores a Network reference; it never binds the process to
 * it (no bindProcessToNetwork anywhere).
 */
internal class UnderlyingNetworkTracker(
    private val connectivityManager: ConnectivityManager,
) : UnderlyingNetworkProvider {
    companion object {
        private const val TAG = "VidiUnderlyingNet"

        /**
         * Pure selection rule for an eligible fallback network. Testable
         * without the Android framework: a candidate needs INTERNET and must
         * NOT be a VPN (never fall back through Vidi's own virtual resolver).
         */
        internal fun isUsableUnderlying(hasInternet: Boolean, isVpn: Boolean): Boolean =
            hasInternet && !isVpn

        /**
         * Pure proof-of-Internet rule for DNS degradation eligibility. A
         * network only proves Internet access when Android validated it and
         * it is not a VPN, so Vidi's own tunnel can never qualify (and
         * duplicate itself) as proof of connectivity.
         */
        internal fun isValidatedPhysicalInternet(
            hasInternet: Boolean,
            isValidated: Boolean,
            isVpn: Boolean,
        ): Boolean = hasInternet && isValidated && !isVpn
    }

    private val lock = Any()

    @Volatile
    private var cachedNetwork: Network? = null

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            maybeCapture(network)
        }

        override fun onCapabilitiesChanged(network: Network, capabilities: NetworkCapabilities) {
            // A network that was initially missing INTERNET/VPN may have
            // gained it (or the VPN may have appeared). Re-evaluate.
            maybeCapture(network)
        }

        override fun onLost(network: Network) {
            synchronized(lock) {
                if (network == cachedNetwork) {
                    cachedNetwork = null
                    Log.w(TAG, "underlying network lost; cleared fallback network")
                }
            }
        }
    }

    private val request = NetworkRequest.Builder()
        .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
        .build()

    override fun start() {
        try {
            connectivityManager.registerNetworkCallback(request, callback)
        } catch (e: Exception) {
            Log.w(TAG, "network callback registration failed", e)
        }
    }

    override fun stop() {
        runCatching { connectivityManager.unregisterNetworkCallback(callback) }
            .onFailure { Log.w(TAG, "unregister callback failed", it) }
    }

    /** Notifies a change without directly marking Vidi healthy (3O). */
    override fun onNetworkChanged() {
        val active = connectivityManager.activeNetwork
        if (active != null) maybeCapture(active)
    }

    private fun maybeCapture(network: Network) {
        val capabilities = connectivityManager.getNetworkCapabilities(network) ?: return
        if (!isUsableUnderlying(capabilities)) return
        synchronized(lock) {
            // Prefer the current default/active network when it is usable.
            val activeNow = connectivityManager.activeNetwork
            if (activeNow == network || cachedNetwork == null) {
                cachedNetwork = network
            }
        }
    }

    private fun isUsableUnderlying(capabilities: NetworkCapabilities): Boolean =
        isUsableUnderlying(
            hasInternet = capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET),
            isVpn = capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN),
        )

    private fun isPhysicalInternet(capabilities: NetworkCapabilities): Boolean =
        isValidatedPhysicalInternet(
            hasInternet = capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET),
            isValidated = capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_VALIDATED),
            isVpn = capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN),
        )

    /**
     * Scans all currently registered networks for a validated, non-VPN
     * network. It intentionally does not reuse the cached fallback network:
     * while Vidi's VPN is the default network, the active network is a VPN
     * and the physical network is only visible through allNetworks().
     */
    override fun hasValidatedPhysicalInternet(): Boolean {
        connectivityManager.activeNetwork?.let { active ->
            connectivityManager.getNetworkCapabilities(active)?.let { capabilities ->
                if (isPhysicalInternet(capabilities)) return true
            }
        }
        for (network in connectivityManager.allNetworks) {
            val capabilities = connectivityManager.getNetworkCapabilities(network) ?: continue
            if (isPhysicalInternet(capabilities)) return true
        }
        return false
    }

    /**
     * Returns the current usable underlying network, re-validating that the
     * stored network is still non-VPN and usable; if it is stale, attempts
     * to select another eligible network. Null when none exists.
     */
    override fun currentUnderlyingNetwork(): UnderlyingNetworkHandle? {
        synchronized(lock) {
            val stored = cachedNetwork
            if (stored != null && isStillUsable(stored)) {
                return AndroidNetworkHandle(stored)
            }
            // Stale/lost: try to re-select from currently active networks.
            if (stored != null) {
                Log.w(TAG, "stored underlying network stale; re-selecting")
                cachedNetwork = null
            }
            val active = connectivityManager.activeNetwork
            if (active != null && isStillUsable(active)) {
                cachedNetwork = active
                return AndroidNetworkHandle(active)
            }
            // Fall back to any currently registered usable network.
            for (network in connectivityManager.allNetworks) {
                if (isStillUsable(network)) {
                    cachedNetwork = network
                    return AndroidNetworkHandle(network)
                }
            }
            return null
        }
    }

    private fun isStillUsable(network: Network): Boolean {
        val capabilities = connectivityManager.getNetworkCapabilities(network) ?: return false
        return isUsableUnderlying(capabilities)
    }

    override fun reportNoInternet() {
        val network = (currentUnderlyingNetwork() as? AndroidNetworkHandle)?.network ?: return
        runCatching { connectivityManager.reportNetworkConnectivity(network, false) }
            .onFailure { Log.w(TAG, "reportNetworkConnectivity failed", it) }
    }

    /** Validates a handle by resolving it to its Network capabilities. */
    override fun isValidUnderlying(handle: UnderlyingNetworkHandle): Boolean {
        val network = (handle as? AndroidNetworkHandle)?.network ?: return false
        return isStillUsable(network)
    }
}
