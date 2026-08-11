package com.vidi.android.worker

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.Dispatchers

/**
 * Per-tunnel runtime for VidiVpnService.
 *
 * One instance exists per tunnel generation. It owns the TUN read loop (via
 * [scope]), the bounded DNS queue ([channel]), and the DoH worker jobs. All
 * of these are tunnel-lifetime resources: a RESTART fully closes the old
 * runtime (channel closed, scope cancelled, workers dead) and builds a fresh
 * one. The service never reuses a closed channel or a cancelled scope.
 */
internal class VpnTunnelRuntime(
    val scope: CoroutineScope,
    private val queueCapacity: Int = VpnWorkerPolicy.DOH_QUEUE_CAPACITY,
) {
    /** True while the tunnel is supposed to be forwarding DNS. */
    @Volatile
    var active = false
        private set

    /** Bounded, drop-newest DNS queue between the TUN reader and workers. */
    val channel: Channel<DnsPacketAction.ForwardDns> =
        Channel(capacity = queueCapacity)

    private val workerJobs = mutableListOf<Job>()
    private var readerJob: Job? = null

    fun markActive() {
        active = true
    }

    fun addWorker(job: Job) {
        synchronized(workerJobs) { workerJobs += job }
    }

    fun workerCount(): Int = synchronized(workerJobs) { workerJobs.size }

    fun setReader(job: Job) {
        readerJob = job
    }

    val isChannelClosedForSend: Boolean get() = channel.isClosedForSend

    /**
     * Terminates this tunnel runtime for good. Idempotent. The channel is
     * closed (draining workers exit), the scope is cancelled, and the
     * runtime no longer reports active. Nothing here touches service
     * lifetime resources — use VpnLifecycleController.stopService for that.
     */
    fun close() {
        active = false
        channel.close()
        scope.cancel()
        readerJob?.cancel()
        synchronized(workerJobs) { workerJobs.forEach { it.cancel() } }
    }
}

/**
 * Owns the split between service-lifetime and tunnel-lifetime resources for
 * VidiVpnService.
 *
 * Service lifetime  — created once in onCreate, torn down only by the final
 * stop (STOP intent, onRevoke, onDestroy):
 *
 *   - the service CoroutineScope (device flows, user-switch receiver jobs,
 *     app-block monitor)
 *   - the network callback and the foreground notification
 *
 * Tunnel lifetime — every startVpn()/stopTunnel()/restart cycle:
 *
 *   - VpnTunnelRuntime (TUN read loop, DNS queue, DoH workers)
 *   - the established ParcelFileDescriptor
 *
 * RESTART must never run final stop semantics: restartTunnel() only replaces
 * the tunnel runtime. stopService() is the only path that permanently marks
 * the service stopped, so a later start attempt fails instead of silently
 * running on dead state.
 */
internal class VpnLifecycleController(
    private val scopeFactory: () -> CoroutineScope = { CoroutineScope(SupervisorJob() + Dispatchers.IO) },
) {
    @Volatile
    private var runtime: VpnTunnelRuntime? = null

    @Volatile
    var serviceStopped = false
        private set

    val isTunnelActive: Boolean get() = runtime?.active == true

    fun currentRuntime(): VpnTunnelRuntime? = runtime

    /**
     * Builds a fresh tunnel runtime. Asserts the service is not stopped and
     * no previous tunnel is still alive, so a cancelled scope or closed
     * channel can never be reused.
     */
    fun newTunnel(): VpnTunnelRuntime {
        require(!serviceStopped) { "cannot create a tunnel after the service was stopped" }
        val existing = runtime
        if (existing != null) {
            if (existing.active) {
                error("a tunnel is already active; call stopTunnel() before creating another")
            }
            existing.close()
        }
        return VpnTunnelRuntime(scopeFactory()).also { runtime = it }
    }

    /** Tears down the current tunnel only. Service-lifetime state survives. */
    fun stopTunnel() {
        runtime?.close()
        runtime = null
    }

    /** The RESTART path: replace the tunnel, keep the service alive. */
    fun restartTunnel(): VpnTunnelRuntime {
        stopTunnel()
        return newTunnel()
    }

    /** Final shutdown. Marks the service stopped; no tunnel can follow. */
    fun stopService() {
        stopTunnel()
        serviceStopped = true
    }
}
