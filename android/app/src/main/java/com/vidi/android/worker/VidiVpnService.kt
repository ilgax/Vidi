package com.vidi.android.worker

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.VpnService
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import android.os.Build
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.util.Log
import androidx.core.app.NotificationCompat
import com.vidi.android.BuildConfig
import com.vidi.android.R
import com.vidi.android.MainActivity
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.local.DeviceStore
import android.app.PendingIntent
import android.content.BroadcastReceiver
import android.content.IntentFilter
import androidx.annotation.StringRes
import androidx.core.content.ContextCompat
import android.os.UserManager
import com.vidi.android.data.local.USER_SWITCH_SOURCE_BROADCAST
import com.vidi.android.data.local.UserSwitchRecorder
import kotlinx.coroutines.*
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow

internal fun runVpnRevokeActions(
    stopVpn: () -> Unit,
    scheduleHeartbeat: () -> Unit,
    showRepairNotification: () -> Unit,
) {
    stopVpn()
    scheduleHeartbeat()
    showRepairNotification()
}

internal fun userSwitchIntentActions(): Set<String> = setOf(
    Intent.ACTION_USER_BACKGROUND,
    Intent.ACTION_USER_FOREGROUND,
)

internal fun userSwitchIntentFilter(): IntentFilter = IntentFilter().apply {
    userSwitchIntentActions().forEach(::addAction)
}

class VidiVpnService : VpnService() {
    companion object {
        private val _connectionState = MutableStateFlow(false)
        val connectionState: StateFlow<Boolean> = _connectionState.asStateFlow()

        private val _dnsProtectionState = MutableStateFlow(DnsFailOpenController.DNS_PROTECTION_MONITORED)
        val dnsProtectionState: StateFlow<String> = _dnsProtectionState.asStateFlow()

        internal fun updateDnsProtectionState(protection: String) {
            _dnsProtectionState.value = protection
        }

        /**
         * Initializes process-visible DNS health for a genuinely new service
         * lifetime. Tunnel RESTART never calls this path, so it cannot erase
         * a live controller's DEGRADED/RECOVERING state.
         */
        internal fun resetDnsProtectionStateForNewService() {
            updateDnsProtectionState(DnsFailOpenController.DNS_PROTECTION_MONITORED)
        }

        private const val NETWORK_CHECKIN_DEBOUNCE_MS = 30_000L
        const val VPN_REPAIR_CHANNEL_ID = "vidi_vpn_repair"
        const val VPN_REPAIR_NOTIFICATION_ID = 99

        fun showRepairNotification(context: Context, @StringRes messageRes: Int) {
            val manager =
                context.getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O &&
                manager.getNotificationChannel(VPN_REPAIR_CHANNEL_ID) == null
            ) {
                manager.createNotificationChannel(
                    NotificationChannel(
                        VPN_REPAIR_CHANNEL_ID,
                        context.getString(R.string.vpn_repair_notification_channel_name),
                        NotificationManager.IMPORTANCE_HIGH,
                    ).apply {
                        description = context.getString(
                            R.string.vpn_repair_notification_channel_description,
                        )
                    },
                )
            }

            val repairIntent = Intent(context, MainActivity::class.java).apply {
                putExtra(MainActivity.EXTRA_REPAIR_VPN, true)
                addFlags(Intent.FLAG_ACTIVITY_CLEAR_TOP or Intent.FLAG_ACTIVITY_SINGLE_TOP)
            }
            val repairPendingIntent = PendingIntent.getActivity(
                context,
                VPN_REPAIR_NOTIFICATION_ID,
                repairIntent,
                PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
            )
            val notification = NotificationCompat.Builder(context, VPN_REPAIR_CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_stat_vidi)
                .setContentTitle(context.getString(R.string.vpn_repair_notification_title))
                .setContentText(context.getString(messageRes))
                .setContentIntent(repairPendingIntent)
                .setAutoCancel(true)
                .setOnlyAlertOnce(true)
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_STATUS)
                .build()
            manager.notify(VPN_REPAIR_NOTIFICATION_ID, notification)
        }
    }

    // ── Service-lifetime state (created once in onCreate; torn down only by
    // the final stop path, never by RESTART) ────────────────────────────────
    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private val deviceStore by lazy { DeviceStore(this) }
    @Volatile
    private var cachedDeviceId: String? = null
    @Volatile
    private var cachedStealthActive = false
    @Volatile
    private var cachedHiddenPackages: Set<String> = emptySet()
    private lateinit var connectivityManager: ConnectivityManager
    private val foregroundAppTracker by lazy { ForegroundAppTracker(this, scope) }
    private val appBlockMonitor by lazy { AppBlockMonitor(this, deviceStore, scope, foregroundAppTracker) }
    private val browserAwareDnsClassifier by lazy {
        BrowserAwareDnsClassifier(
            foregroundSnapshot = foregroundAppTracker::snapshot,
            nowElapsedRealtimeMs = { SystemClock.elapsedRealtime() },
            nowWallClockMs = { System.currentTimeMillis() },
        )
    }
    @Volatile
    private var lastRecoveryCheckinAt = 0L
    private var userSwitchReceiver: BroadcastReceiver? = null

    // ── Tunnel-lifetime state (rebuilt on every start/restart) ─────────────
    private val lifecycle = VpnLifecycleController()

    // ── Service-lifetime DNS fail-open controller (survives tunnel RESTART,
    // reset only on full service start) ─────────────────────────────────────
    private val connectivityManagerForController by lazy {
        getSystemService(ConnectivityManager::class.java)
    }
    private val dnsFailOpenController: DnsFailOpenController by lazy {
        val dnsFallbackResolver =
            AndroidRawDnsFallbackResolver(
                executor = java.util.concurrent.Executors.newSingleThreadExecutor(),
            )
        DnsFailOpenController(
            dohGateway = VidiDoHClient(
                callFactory = { ApiClient.dnsDoHClient.newCall(it) },
                authHeader = { cachedDeviceId },
                browserAwareDnsMetadata = browserAwareDnsClassifier::observe,
            ),
            fallbackResolver = dnsFallbackResolver,
            networkProvider = UnderlyingNetworkTracker(connectivityManagerForController),
            breaker = DnsCircuitBreaker(MonotonicClock { SystemClock.elapsedRealtime() }),
            scope = scope,
            onProtectionChanged = { controller ->
                // Expose the DNS protection mode to the heartbeat health
                // payload and expedite a heartbeat only on mode transitions
                // (controller debounces; a single transition fires once).
                updateDnsProtectionState(controller.currentProtection())
                HeartbeatWorker.triggerNow(applicationContext)
            },
            // Emergency fallback is only legitimate while the local device
            // identity exists; losing it while degraded disables fallback.
            localIdentityPresent = { cachedDeviceId != null },
            // Full service stop only (not tunnel RESTART): release the
            // fallback executor so no thread leaks per service recreation.
            onFullStop = { dnsFallbackResolver.close() },
        )
    }

    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            val capabilities = connectivityManager.getNetworkCapabilities(network) ?: return
            if (capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN) ||
                !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            ) {
                return
            }
            // A physical (non-VPN) network appeared: re-arm degraded probing
            // so a new network can be probed promptly (never directly marks
            // Vidi healthy — the probe must still succeed).
            dnsFailOpenController.onNetworkChange()
            val now = SystemClock.elapsedRealtime()
            if (now - lastRecoveryCheckinAt < NETWORK_CHECKIN_DEBOUNCE_MS) return
            lastRecoveryCheckinAt = now
            HeartbeatWorker.triggerNow(applicationContext)
        }

        override fun onLost(network: Network) {
            dnsFailOpenController.onNetworkChange()
        }
    }

    override fun onCreate() {
        super.onCreate()
        // dnsProtectionState is process-static. A newly created service is a
        // fresh service lifetime, so clear a stale degraded value before any
        // heartbeat collector can observe it. Tunnel RESTART never calls
        // onCreate and therefore preserves the live controller state.
        resetDnsProtectionStateForNewService()
        createNotificationChannel()
        scope.launch {
            deviceStore.deviceIdFlow.collect { cachedDeviceId = it }
        }
        scope.launch {
            deviceStore.stealthModeFlow.collect { cachedStealthActive = it }
        }
        scope.launch {
            deviceStore.hiddenScreenTimePackagesFlow.collect { cachedHiddenPackages = it }
        }
        foregroundAppTracker.start()
        appBlockMonitor.start()
        connectivityManager = getSystemService(ConnectivityManager::class.java)
        connectivityManager.registerDefaultNetworkCallback(networkCallback)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == "STOP") {
            stopVpn()
            return START_NOT_STICKY
        }
        if (intent?.action == "RESTART") {
            // Rebuild only the tunnel: fresh TUN, fresh DNS worker queue and
            // workers, fresh read loop — while the foreground service and all
            // service-lifetime resources stay alive. Never calls stopSelf().
            stopTunnel()
            startVpn()
            return START_STICKY
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(1, createNotification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(1, createNotification())
        }

        // Fresh service start (not RESTART): start DNS protection MONITORED
        // and boot the single service-lifetime network tracker + probe loop.
        if (intent?.action != "RESTART") {
            dnsFailOpenController.start()
            // Reflect the controller's current state. This remains monitored
            // for a fresh service, but does not overwrite degraded/recovering
            // health when Android delivers another ordinary start intent to
            // the same running service instance.
            updateDnsProtectionState(dnsFailOpenController.currentProtection())
        }

        startVpn()
        return START_STICKY
    }

    private fun startVpn() {
        if (lifecycle.currentRuntime()?.active == true) return

        val exclusions = StealthVpnPolicy.builderExclusions(
            stealthActive = cachedStealthActive,
            hiddenPackages = cachedHiddenPackages,
            selfPackage = packageName,
        )

        // Prefer IPv4+IPv6 DNS-only capture, but fall back to IPv4-only when
        // the device network stack rejects the IPv6 address/route — some
        // carriers and VPN-aware devices cannot establish a tunnel with IPv6.
        val vpnInterface = establishTunnel(ipv6 = true, exclusions)
            ?: establishTunnel(ipv6 = false, exclusions)
        if (vpnInterface == null) {
            Log.e("VidiVpn", "VPN interface establishment returned null")
            _connectionState.value = false
            // Use the full-stop path so service-lifetime resources, including
            // the fallback resolver executor, are released on setup failure.
            stopVpn()
            return
        }

        // Fresh per-tunnel runtime: owns the TUN fd, reader, writer, scope,
        // bounded DNS queue, and worker pool for this generation only.
        val runtime = lifecycle.newTunnel(ParcelTunnelFd(vpnInterface))
        runtime.markActive()
        _connectionState.value = true
        HeartbeatWorker.triggerNow(applicationContext)
        registerUserSwitchReceiver()
        (getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager)
            .cancel(VPN_REPAIR_NOTIFICATION_ID)

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S) {
            scope.launch(Dispatchers.IO) {
                val userManager = getSystemService(UserManager::class.java)
                val changed = userManager?.let {
                    deviceStore.userSwitchRecorder().reconcile(it.isUserForeground)
                } ?: false
                if (changed) HeartbeatWorker.triggerNow(applicationContext)
            }
        }

        startWorkerPool(runtime)
        appBlockMonitor.startMonitoring()
        runtime.setReader(runtime.scope.launch {
            readPackets(runtime)
        })
    }

    private fun establishTunnel(
        ipv6: Boolean,
        exclusions: Set<String>,
    ): ParcelFileDescriptor? {
        return try {
            val builder = Builder()
                .setSession(getString(R.string.vpn_session_name))
                .addAddress(VpnRoutingPolicy.CLIENT_ADDRESS, 32)
                .addDnsServer(VpnRoutingPolicy.DNS_ADDRESS)
                .setBlocking(VpnRoutingPolicy.BLOCKING_IO)
                .setMtu(1500)

            if (ipv6) {
                builder
                    .addAddress(VpnRoutingPolicy.CLIENT_ADDRESS_V6, VpnRoutingPolicy.CLIENT_PREFIX_V6)
                    .addDnsServer(VpnRoutingPolicy.DNS_ADDRESS_V6)
                    .addRoute(
                        VpnRoutingPolicy.DNS_ADDRESS_V6,
                        VpnRoutingPolicy.DNS_ROUTE_V6_PREFIX,
                    )
            }

            builder.addRoute(VpnRoutingPolicy.DNS_ADDRESS, 32)

            exclusions.forEach(builder::addDisallowedApplication)

            builder.establish()
        } catch (e: Exception) {
            Log.e(
                "VidiVpn",
                "VPN establishment failed (ipv6=$ipv6)",
                e,
            )
            null
        }
    }

    private fun startWorkerPool(runtime: VpnTunnelRuntime) {
        repeat(VpnWorkerPolicy.DOH_WORKER_COUNT) {
            runtime.addWorker(runtime.scope.launch(Dispatchers.IO) {
                dohWorkerLoop(runtime)
            })
        }
    }

    /**
     * Blocks reading the TUN fd, classifying every packet without doing
     * network I/O, and hands DNS queries to the bounded worker-pool channel.
     * A full channel drops the newest query (resolver retransmits) instead of
     * blocking the reader, so one slow DoH call can never stall all DNS.
     * Non-DNS packets are answered inline. All I/O goes through the
     * generation-owned runtime: the reader stream and the writer belong to
     * this tunnel instance alone, so cleanup can never touch a newer
     * generation's resources.
     */
    private fun readPackets(runtime: VpnTunnelRuntime) {
        val inputStream = runtime.openReader()
        val buffer = ByteArray(VpnWorkerPolicy.READ_BUFFER_SIZE)

        while (runtime.active) {
            try {
                val length = inputStream.read(buffer)
                if (length <= 0) continue
                val packet = buffer.copyOf(length)
                when (val action = DnsPacketClassifier.classify(packet)) {
                    is DnsPacketAction.ForwardDns -> {
                        if (!runtime.channel.trySend(action).isSuccess && BuildConfig.DEBUG) {
                            Log.d("VidiVpn", "DNS queue full; dropping newest query")
                        }
                    }
                    is DnsPacketAction.RejectTcp -> {
                        val ihl = ipHeaderLen(packet)
                        runtime.write(buildTcpReset(packet, ihl, srcPort(packet, ihl), dstPort(packet, ihl)))
                    }
                    is DnsPacketAction.RejectUdp -> {
                        val ihl = ipHeaderLen(packet)
                        runtime.write(buildIcmpPortUnreachable(packet, ihl))
                    }
                    is DnsPacketAction.DropNonIpv4 -> {
                        if (BuildConfig.DEBUG) {
                            Log.d("VidiVpn", "Dropping non-IPv4 non-IPv6 packet")
                        }
                    }
                    DnsPacketAction.DropMalformed -> Unit
                }
            } catch (e: Exception) {
                if (runtime.active) {
                    Log.e("VidiVpn", "Error reading packet", e)
                }
            }
        }
        runCatching { inputStream.close() }
    }

    private fun ipHeaderLen(packet: ByteArray): Int = (packet[0].toInt() and 0x0F) * 4

    private fun srcPort(packet: ByteArray, headerOffset: Int): Int =
        ((packet[headerOffset].toInt() and 0xFF) shl 8) or (packet[headerOffset + 1].toInt() and 0xFF)

    private fun dstPort(packet: ByteArray, headerOffset: Int): Int =
        ((packet[headerOffset + 2].toInt() and 0xFF) shl 8) or (packet[headerOffset + 3].toInt() and 0xFF)

    private fun dnsPayloadOf(packet: ByteArray, ihl: Int): ByteArray =
        packet.copyOfRange(ihl + 8, packet.size)

    /**
     * Worker pool loop: consume DNS queries from the bounded channel, run the
     * DoH round-trip concurrently, and write either the resolved response or a
     * SERVFAIL (fail-closed) back to the TUN fd. One slow query can never block
     * the reader or other queries.
     */
    private suspend fun dohWorkerLoop(runtime: VpnTunnelRuntime) {
        for (forward in runtime.channel) {
            if (!runtime.active) return
            try {
                val packet = forward.packet
                val version = (packet[0].toInt() and 0xF0) shr 4
                val headerOffset = if (version == 6) {
                    DnsPacketClassifier.IPV6_HEADER_LEN
                } else {
                    ipHeaderLen(packet)
                }
                val dnsPayload = dnsPayloadOf(packet, headerOffset)
                // Fail-open routing: Vidi DoH in MONITORED, Android
                // underlying-network resolver in DEGRADED, recovery trial in
                // RECOVERING. null => fail closed (SERVFAIL).
                val responsePayload = dnsFailOpenController.handleUserDns(dnsPayload)
                val responsePacket = when {
                    version == 6 -> buildDnsResponseV6(
                        original = packet,
                        srcPort = srcPort(packet, headerOffset),
                        dstPort = dstPort(packet, headerOffset),
                        dnsResponse = responsePayload
                            ?: failClosedResponse(dnsPayload),
                    )
                    else -> buildDnsResponse(
                        original = packet,
                        ihl = headerOffset,
                        srcPort = srcPort(packet, headerOffset),
                        dstPort = dstPort(packet, headerOffset),
                        dnsResponse = responsePayload
                            ?: failClosedResponse(dnsPayload),
                    )
                }
                // The runtime re-checks active under its own write lock so a
                // stale DoH response from an old generation can never land in
                // a newer tunnel's writer.
                runtime.write(responsePacket)
            } catch (e: kotlinx.coroutines.CancellationException) {
                // Tunnel shutdown/restart cancellation must never be counted
                // as a Vidi DNS outage by the circuit breaker.
                throw e
            } catch (e: Exception) {
                Log.e("VidiVpn", "Error forwarding DNS", e)
            }
        }
    }

    private fun failClosedResponse(dnsPayload: ByteArray): ByteArray {
        Log.w("VidiVpn", "Monitored DNS unavailable; responding SERVFAIL (fail closed)")
        return PacketBuilder.buildServFail(dnsPayload)
    }

    // ── DNS Response Builder ───────────────────────────────────────────────
    // Packet manipulation is delegated to PacketBuilder for unit testability.

    private fun buildDnsResponse(
        original: ByteArray, ihl: Int,
        srcPort: Int, dstPort: Int,
        dnsResponse: ByteArray
    ): ByteArray = PacketBuilder.buildDnsResponse(original, ihl, srcPort, dstPort, dnsResponse)

    private fun buildDnsResponseV6(
        original: ByteArray,
        srcPort: Int, dstPort: Int,
        dnsResponse: ByteArray,
    ): ByteArray = PacketBuilder.buildDnsResponseV6(
        original = original,
        ipv6HeaderLen = DnsPacketClassifier.IPV6_HEADER_LEN,
        srcPort = srcPort,
        dstPort = dstPort,
        dnsResponse = dnsResponse,
    )

    // Reject TCP queries to the virtual resolver so the caller fails fast
    // instead of waiting for a response that will never arrive.
    private fun buildTcpReset(
        original: ByteArray, ihl: Int, srcPort: Int, dstPort: Int
    ): ByteArray = PacketBuilder.buildTcpReset(original, ihl, srcPort, dstPort)

    // Reject non-DNS UDP queries to the virtual resolver with ICMP port unreachable.
    private fun buildIcmpPortUnreachable(original: ByteArray, ihl: Int): ByteArray =
        PacketBuilder.buildIcmpPortUnreachable(original, ihl)

    override fun onRevoke() {
        super.onRevoke()
        runVpnRevokeActions(
            stopVpn = ::stopVpn,
            scheduleHeartbeat = { HeartbeatWorker.triggerNow(applicationContext) },
            showRepairNotification = {
                showRepairNotification(
                    applicationContext,
                    R.string.vpn_repair_notification_revoke_text,
                )
            },
        )
    }

    /**
     * Tunnel-only teardown. Used by RESTART. Closes the current generation's
     * TUN fd (waking its blocked reader), cancels its scope (reader + DNS
     * workers), closes its DNS queue, and resets connection state. Every
     * resource closed here belongs to the generation being torn down — the
     * foreground service, the app-block monitor policy job, and the service
     * scope keep running so a fresh tunnel can follow.
     */
    private fun stopTunnel() {
        appBlockMonitor.stopMonitoring()
        unregisterUserSwitchReceiver()
        lifecycle.stopTunnel()
        _connectionState.value = false
    }

    /**
     * Full service stop. Tears the tunnel down, then permanently cancels
     * service-lifetime resources: the service scope, the app-block monitor,
     * the foreground service, and the process. stopSelf() is only ever
     * reached through this path — never through RESTART.
     */
    private fun stopVpn() {
        stopTunnel()
        appBlockMonitor.stop()
        foregroundAppTracker.stop()
        dnsFailOpenController.stop()
        lifecycle.stopService()
        scope.cancel()
        stopForeground(true)
        stopSelf()
    }

    private fun registerUserSwitchReceiver() {
        if (userSwitchReceiver != null) return

        val receiver = object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) {
                val action = intent.action ?: return
                if (
                    action != Intent.ACTION_USER_BACKGROUND &&
                    action != Intent.ACTION_USER_FOREGROUND
                ) {
                    return
                }

                val pendingResult = goAsync()
                val job = scope.launch(Dispatchers.IO) {
                    try {
                        val recorder: UserSwitchRecorder = deviceStore.userSwitchRecorder()
                        val changed = if (action == Intent.ACTION_USER_BACKGROUND) {
                            recorder.recordBackground(USER_SWITCH_SOURCE_BROADCAST)
                        } else {
                            recorder.recordForeground(USER_SWITCH_SOURCE_BROADCAST)
                        }
                        if (changed) HeartbeatWorker.triggerNow(applicationContext)
                    } catch (e: Exception) {
                        Log.e("VidiVpn", "Failed to persist user switch", e)
                    }
                }
                job.invokeOnCompletion { pendingResult.finish() }
            }
        }

        ContextCompat.registerReceiver(
            this,
            receiver,
            userSwitchIntentFilter(),
            ContextCompat.RECEIVER_NOT_EXPORTED,
        )
        userSwitchReceiver = receiver
    }

    private fun unregisterUserSwitchReceiver() {
        val receiver = userSwitchReceiver ?: return
        userSwitchReceiver = null
        runCatching { unregisterReceiver(receiver) }
    }

    override fun onDestroy() {
        runCatching { connectivityManager.unregisterNetworkCallback(networkCallback) }
        super.onDestroy()
        stopVpn()
    }

    private fun createNotificationChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val channel = NotificationChannel(
                "vidi_vpn",
                getString(R.string.vpn_notification_channel_name),
                NotificationManager.IMPORTANCE_LOW
            ).apply {
                description = getString(R.string.vpn_notification_channel_description)
            }
            val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            manager.createNotificationChannel(channel)
        }
    }

    private fun createNotification(): Notification {
        return NotificationCompat.Builder(this, "vidi_vpn")
            .setContentTitle(getString(R.string.vpn_notification_title))
            .setContentText(getString(R.string.vpn_notification_text))
            .setSmallIcon(R.drawable.ic_stat_vidi)
            .setOngoing(true)
            .build()
    }

}
