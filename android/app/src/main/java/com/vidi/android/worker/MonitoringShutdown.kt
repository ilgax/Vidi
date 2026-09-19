package com.vidi.android.worker

/**
 * Ordered terminal shutdown for an authenticated server-side device removal.
 * Only this authoritative path may release Secure Lock; ordinary cleanup does
 * not go through this class.
 */
internal class MonitoringShutdown(
    private val releaseSecureLock: suspend () -> Unit,
    private val clearIdentity: suspend () -> Unit,
    private val clearMediaActivity: suspend () -> Unit,
    private val cancelHeartbeatWork: suspend () -> Unit,
    private val stopVpn: () -> Unit,
) {
    suspend fun run() {
        releaseSecureLock()
        clearIdentity()
        clearMediaActivity()
        cancelHeartbeatWork()
        stopVpn()
    }
}