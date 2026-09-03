package com.vidi.android.worker

import android.os.ParcelFileDescriptor
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.Dispatchers
import java.io.FileDescriptor
import java.io.FileInputStream
import java.io.FileOutputStream

/**
 * Generation-owned handle to the TUN endpoint. Abstracts the Android
 * ParcelFileDescriptor so JVM tests can exercise generation isolation
 * without an Android runtime.
 */
internal interface TunnelFd {
    val fileDescriptor: FileDescriptor
    val isClosed: Boolean
    fun close()
}

/** Android-backed TUN handle wrapping a ParcelFileDescriptor. */
internal class ParcelTunnelFd(private val pfd: ParcelFileDescriptor) : TunnelFd {
    @Volatile
    private var closedFlag = false

    override val fileDescriptor: FileDescriptor get() = pfd.fileDescriptor
    override val isClosed: Boolean get() = closedFlag

    override fun close() {
        if (closedFlag) return
        closedFlag = true
        pfd.close()
    }
}

/**
 * Write sink for exactly one tunnel generation. The default implementation
 * writes to the generation's own ParcelFileDescriptor; tests inject a
 * recording fake to prove stale writers can never affect a newer generation.
 */
internal interface TunnelWriter {
    fun write(bytes: ByteArray)
    fun close() {}
}

private class ParcelTunnelWriter(fd: TunnelFd) : TunnelWriter {
    private val out = FileOutputStream(fd.fileDescriptor)

    override fun write(bytes: ByteArray) {
        out.write(bytes)
    }

    override fun close() {
        runCatching { out.close() }
    }
}

/**
 * Per-tunnel runtime for VidiVpnService.
 *
 * One instance exists per tunnel generation. It owns EVERY resource of that
 * generation:
 *
 *   - the established TUN [fd] (ParcelFileDescriptor)
 *   - the read side (FileInputStream) of the TUN
 *   - the write side (TunnelWriter) of the TUN
 *   - the bounded DNS queue ([channel])
 *   - the per-tunnel [scope] (reader job + DoH worker jobs)
 *
 * Because fd, reader, writer, scope and channel are all generation-owned,
 * generation A can never close, null, replace, or write to generation B's
 * TUN writer. Old reader cleanup only ever closes resources that belong to
 * the old runtime, and old DoH workers re-check [active] inside the write
 * lock immediately before writing — a stale response can never reach a
 * newer tunnel.
 */
internal class VpnTunnelRuntime(
    val fd: TunnelFd,
    val scope: CoroutineScope,
    private val queueCapacity: Int = VpnWorkerPolicy.DOH_QUEUE_CAPACITY,
    private val writerSupplier: (TunnelFd) -> TunnelWriter = { ParcelTunnelWriter(it) },
) {
    /** True while this tunnel is supposed to be forwarding DNS. */
    @Volatile
    var active = false
        private set

    /** Bounded, drop-newest DNS queue between the TUN reader and workers. */
    val channel: Channel<DnsPacketAction.ForwardDns> =
        Channel(capacity = queueCapacity)

    private var writer: TunnelWriter? = null
    private var readerStream: FileInputStream? = null
    private val ioLock = Any()
    @Volatile
    private var closedFlag = false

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

    val isClosed: Boolean get() = closedFlag || fd.isClosed

    /** The generation-owned writer instance, for test observation. */
    fun currentWriter(): TunnelWriter? = writer

    /**
     * Opens the read side of the TUN. Called exactly once by the reader of
     * this generation.
     */
    fun openReader(): FileInputStream = synchronized(ioLock) {
        readerStream?.let { return it }
        return FileInputStream(fd.fileDescriptor).also { readerStream = it }
    }

    /**
     * Writes a DNS/ICMP response into this generation's TUN. No-op when the
     * generation is no longer active or already closed; the check happens
     * again inside the write lock so a stale worker cannot race a newer
     * generation's writer. Idempotent and safe after [close].
     */
    fun write(bytes: ByteArray) {
        if (!active || fd.isClosed) return
        synchronized(ioLock) {
            if (!active || fd.isClosed) return
            val w = writer ?: writerSupplier(fd).also { writer = it }
            runCatching { w.write(bytes) }
        }
    }

    /**
     * Terminates this tunnel runtime for good. Idempotent. Closes the
     * generation's fd (waking any blocked read immediately), closes the
     * channel (draining workers exit), cancels the scope, and closes the
     * generation-owned streams. Nothing here touches service-lifetime
     * resources — use VpnLifecycleController.stopService for that.
     */
    fun close() {
        if (closedFlag) return
        closedFlag = true
        active = false
        fd.close()
        synchronized(ioLock) {
            writer?.close()
            runCatching { readerStream?.close() }
            writer = null
            readerStream = null
        }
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
 * Service lifetime  — created once in onCreate, torn down only by a final
 * stop (STOP intent or onDestroy). onRevoke keeps the service lifetime alive
 * so the monitoring VPN can be restored after the system disconnects it:
 *
 *   - the service CoroutineScope (device flows, user-switch receiver jobs,
 *     app-block monitor)
 *   - the network callback and the foreground notification
 *
 * Tunnel lifetime — every startVpn()/stopTunnel()/restart cycle:
 *
 *   - VpnTunnelRuntime (TUN fd, read/write sides, DNS queue, DoH workers)
 *
 * RESTART must never run final stop semantics: restartTunnel() only replaces
 * the tunnel runtime. stopService() is the only path that permanently marks
 * the service stopped, so a later start attempt fails instead of silently
 * running on dead state.
 */
internal class VpnLifecycleController(
    private val scopeFactory: () -> CoroutineScope = { CoroutineScope(SupervisorJob() + Dispatchers.IO) },
    private val runtimeFactory: (TunnelFd) -> VpnTunnelRuntime = { fd ->
        VpnTunnelRuntime(fd, scopeFactory())
    },
) {
    private val runtimeLock = Any()

    @Volatile
    private var runtime: VpnTunnelRuntime? = null

    @Volatile
    var serviceStopped = false
        private set

    val isTunnelActive: Boolean get() = runtime?.active == true

    fun currentRuntime(): VpnTunnelRuntime? = runtime

    /**
     * Builds a fresh tunnel runtime owning [fd]. Asserts the service is not
     * stopped and no previous tunnel is still alive, so a cancelled scope or
     * closed channel can never be reused, and an old fd is always closed
     * before a new generation takes over.
     */
    fun newTunnel(fd: TunnelFd): VpnTunnelRuntime {
        return synchronized(runtimeLock) {
            require(!serviceStopped) { "cannot create a tunnel after the service was stopped" }
            val existing = runtime
            if (existing != null) {
                if (existing.active) {
                    error("a tunnel is already active; call stopTunnel() before creating another")
                }
                existing.close()
            }
            runtimeFactory(fd).also { runtime = it }
        }
    }

    /** Tears down the current tunnel only. Service-lifetime state survives. */
    fun stopTunnel() {
        synchronized(runtimeLock) {
            runtime?.close()
            runtime = null
        }
    }

    /**
     * Stops [candidate] only when it is still the active generation. A reader
     * from an older generation must never tear down a newer replacement.
     */
    fun stopTunnelIfCurrent(candidate: VpnTunnelRuntime): Boolean {
        return synchronized(runtimeLock) {
            if (runtime !== candidate) return@synchronized false
            candidate.close()
            runtime = null
            true
        }
    }

    /** The RESTART path: replace the tunnel, keep the service alive. */
    fun restartTunnel(fd: TunnelFd): VpnTunnelRuntime {
        stopTunnel()
        return newTunnel(fd)
    }

    /** Final shutdown. Marks the service stopped; no tunnel can follow. */
    fun stopService() {
        synchronized(runtimeLock) {
            runtime?.close()
            runtime = null
            serviceStopped = true
        }
    }
}
