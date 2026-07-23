package com.vidi.android.worker

internal class MonitoringShutdown(
    private val clearIdentity: suspend () -> Unit,
    private val cancelHeartbeatWork: () -> Unit,
    private val stopVpn: () -> Unit,
) {
    suspend fun run() {
        clearIdentity()
        cancelHeartbeatWork()
        stopVpn()
    }
}
