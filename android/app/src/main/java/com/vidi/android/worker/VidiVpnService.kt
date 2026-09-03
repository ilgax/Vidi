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
import android.os.Handler
import android.os.Looper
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
    scheduleRecovery: () -> Unit,
    showRepairNotification: () -> Unit,
    finalShutdown: Boolean = false,
    stopService: () -> Unit = {},
) {
    if (finalShutdown) {
        stopVpn()
        stopService()
        return
    }
    stopVpn()
    scheduleRecovery()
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

        private val monitoredDnsDiagnostics = DnsCircuitBreaker.Diagnostics(
            state = DnsCircuitBreaker.State.MONITORED,
            lastEligibleReason = null,
            degradedDurationMs = null,
        )

        @Volatile
        private var dnsDiagnosticsProvider: () -> DnsCircuitBreaker.Diagnostics = {
            monitoredDnsDiagnostics
        }

        internal fun updateDnsProtectionState(protection: String) {
            _dnsProtectionState.value = protection
        }

        internal fun dnsProtectionDiagnostics(): DnsCircuitBreaker.Diagnostics =
            dnsDiagnosticsProvider()

        internal fun setDnsProtectionDiagnosticsProvider(
            provider: () -> DnsCircuitBreaker.Diagnostics,
        ) {
            dnsDiagnosticsProvider = provider
        }

        internal fun resetDnsProtectionStateForNewService() {
            updateDnsProtectionState(DnsFailOpenController.DNS_PROTECTION_MONITORED)
            setDnsProtectionDiagnosticsProvider { monitoredDnsDiagnostics }
        }

        private const val NETWORK_CHECKIN_DEBOUNCE_MS = 30_000L
        const val VPN_REPAIR_CHANNEL_ID = "vidi_vpn_repair"
        const val VPN_REPAIR_NOTIFICATION_ID = 99

        private val recoveryCoordinator = VpnRecoveryCoordinator()
        @Volatile
        private var activeService: VidiVpnService? = null

        /** Starts monitoring from an intentional Vidi/UI request. */
        fun startMonitoring(context: Context) {
            VpnMonitoringExpectation.setExpected(context, true)
            ContextCompat.startForegroundService(
                context.applicationContext,
                Intent(context, VidiVpnService::class.java),
            )
        }

        /** Restarts the tunnel from an intentional diagnostic/UI request. */
        fun restartMonitoring(context: Context) {
            VpnMonitoringExpectation.setExpected(context, true)
            ContextCompat.startForegroundService(
                context.applicationContext,
                Intent(context, VidiVpnService::class.java).apply { action = "RESTART" },
            )
        }

        /** Explicit Vidi shutdown; this must survive future watchdog runs. */
        fun stopMonitoring(context: Context) {
            markMonitoringNotExpected(context)
            context.applicationContext.startService(
                Intent(context, VidiVpnService::class.java).apply { action = "STOP" },
            )
        }

        internal fun markMonitoringNotExpected(context: Context) {
            VpnMonitoringExpectation.setExpected(context, false)
            VpnRecoveryWorker.cancel(context)
            recoveryCoordinator.cancelAutomaticRecovery()
            activeService?.cancelRecoveryCallbacks()
        }

        /** Called by HeartbeatWorker after it has gathered the current snapshot. */
        internal fun recoverIfNeeded(
            context: Context,
            snapshot: VpnRecoverySnapshot,
        ) {
            activeService?.requestRecovery(snapshot, prompt = false)
                ?: handleRecoveryWithoutLiveService(context.applicationContext, snapshot)
        }

        private fun handleRecoveryWithoutLiveService(
            context: Context,
            snapshot: VpnRecoverySnapshot,
        ) {
            if (!snapshot.enrolled || !snapshot.monitoringExpected || snapshot.vpnActive) return
            if (!snapshot.vpnConsentGranted) {
                showConsentRepairNotification(context)
            } else {
                Log.i(
                    "VidiVpn",
                    "No live service for VPN recovery; waiting for START_STICKY restart",
                )
            }
        }

        private fun vpnConsentGranted(context: Context): Boolean = runCatching {
            VpnService.prepare(context) == null
        }.getOrElse {
            Log.w("VidiVpn", "Could not check VPN consent", it)
            false
        }

        private fun showRepairNotificationOnce(context: Context, @StringRes messageRes: Int) {
            if (recoveryCoordinator.shouldShowRepairNotification()) {
                showRepairNotification(context, messageRes)
            }
        }

        private fun showConsentRepairNotification(context: Context) {
            if (recoveryCoordinator.shouldShowRepairNotification(consentRequired = true)) {
                showRepairNotification(
                    context,
                    R.string.vpn_repair_notification_consent_text,
                )
            }
        }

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

    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private val recoveryHandler = Handler(Looper.getMainLooper())
    @Volatile
    private var promptRecoveryRunnable: Runnable? = null
    @Volatile
    private var tunnelRecoveryRunnable: Runnable? = null
    private val deviceStore by lazy { DeviceStore(this) }
    @Volatile
    private var cachedDeviceId: String? = null
    @Volatile
    private var cachedStealthActive = false
    @Volatile
    private var cachedHiddenPackages: Set<String> = emptySet()
    private lateinit var connectivityManager: ConnectivityManager
    private val browserPackageRegistry by lazy { BrowserPackageRegistry(packageManager) }
    private val foregroundAppTracker by lazy { ForegroundAppTracker(this, scope) }
    private val appBlockMonitor by lazy { AppBlockMonitor(this, deviceStore, scope, foregroundAppTracker) }
    private val browserAwareDnsClassifier by lazy {
        BrowserAwareDnsClassifier(
            foregroundSnapshot = foregroundAppTracker::snapshot,
            nowElapsedRealtimeMs = { SystemClock.elapsedRealtime() },
            nowWallClockMs = { System.currentTimeMillis() },
            isBrowserPackage = browserPackageRegistry::isBrowser,
        )
    }
    @Volatile
    private var lastRecoveryCheckinAt = 0L
    private var userSwitchReceiver: BroadcastReceiver? = null
    private var browserPackageReceiverRegistered = false
    private val browserPackageRefreshCoordinator = BrowserPackageRefreshCoordinator {
        refreshBrowserPackagesAsync()
    }
    private val browserPackageReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            browserPackageRefreshCoordinator.onPackageChange(
                action = intent.action,
                dataScheme = intent.data?.scheme,
            )
        }
    }

    private val lifecycle = VpnLifecycleController()
    @Volatile
    private var finalStopRequested = false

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
                transportReset = { ApiClient.dnsDoHClient.connectionPool.evictAll() },
            ),
            fallbackResolver = dnsFallbackResolver,
            networkProvider = UnderlyingNetworkTracker(connectivityManagerForController),
            breaker = DnsCircuitBreaker(MonotonicClock { SystemClock.elapsedRealtime() }),
            scope = scope,
            onProtectionChanged = { controller ->
                updateDnsProtectionState(controller.currentProtection())
                HeartbeatWorker.triggerNow(applicationContext)
            },
            localIdentityPresent = { cachedDeviceId != null },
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
        activeService = this
        _connectionState.value = false
        resetDnsProtectionStateForNewService()
        setDnsProtectionDiagnosticsProvider { dnsFailOpenController.diagnostics() }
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
        registerBrowserPackageReceiver()
        refreshBrowserPackagesAsync()
        foregroundAppTracker.start()
        appBlockMonitor.start()
        connectivityManager = getSystemService(ConnectivityManager::class.java)
        connectivityManager.registerDefaultNetworkCallback(networkCallback)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == "STOP") {
            finalStopRequested = true
            markMonitoringNotExpected(this)
            stopVpn()
            return START_NOT_STICKY
        }
        if (!VpnMonitoringExpectation.isExpected(this)) {
            finalStopRequested = true
            stopVpn()
            return START_NOT_STICKY
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(1, createNotification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(1, createNotification())
        }

        if (intent?.action == "RESTART") {
            stopTunnel()
            startVpn()
            return START_STICKY
        }

        dnsFailOpenController.start()
        updateDnsProtectionState(dnsFailOpenController.currentProtection())

        startVpn()
        return START_STICKY
    }

    /** Schedules the one delayed attempt made after a revoke/disconnect. */
    private fun schedulePromptRecovery() {
        if (!recoveryCoordinator.schedulePromptRecovery()) return
        val runnable = Runnable {
            promptRecoveryRunnable = null
            scope.launch(Dispatchers.IO) {
                requestRecovery(readRecoverySnapshot(), prompt = true)
            }
        }
        promptRecoveryRunnable = runnable
        recoveryHandler.postDelayed(
            runnable,
            VpnRecoveryCoordinator.IMMEDIATE_RECOVERY_DELAY_MS,
        )
    }

    /**
     * Schedules a retry on this live foreground service. WorkManager and the
     * heartbeat can also request this path, but neither needs to start an FGS.
     */
    private fun scheduleTunnelRecovery(delayMs: Long) {
        if (finalStopRequested || !VpnMonitoringExpectation.isExpected(this)) return
        cancelScheduledTunnelRecovery()
        val runnable = Runnable {
            tunnelRecoveryRunnable = null
            scope.launch(Dispatchers.IO) {
                requestRecovery(readRecoverySnapshot(), prompt = false)
            }
        }
        tunnelRecoveryRunnable = runnable
        recoveryHandler.postDelayed(runnable, delayMs.coerceAtLeast(0L))
    }

    private fun requestRecovery(
        snapshot: VpnRecoverySnapshot,
        prompt: Boolean,
    ) {
        val now = SystemClock.elapsedRealtime()
        val action = if (prompt) {
            recoveryCoordinator.requestPromptRecovery(snapshot, now)
        } else {
            recoveryCoordinator.requestWatchdogRecovery(snapshot, now)
        }
        when (action) {
            VpnRecoveryAction.NONE -> Unit
            VpnRecoveryAction.SHOW_REPAIR -> showConsentRepairNotification(applicationContext)
            VpnRecoveryAction.START_TUNNEL -> requestTunnelRecoveryNow()
        }
    }

    /**
     * Revalidates all automatic-recovery gates before entering the existing
     * tunnel establishment path. The final active-runtime check is performed
     * on the service handler immediately before startVpn() to prevent races.
     */
    private fun requestTunnelRecoveryNow() {
        cancelScheduledTunnelRecovery()
        scope.launch(Dispatchers.IO) {
            val snapshot = readRecoverySnapshot()
            when {
                !snapshot.enrolled || !snapshot.monitoringExpected || snapshot.vpnActive -> return@launch
                !snapshot.vpnConsentGranted -> {
                    showConsentRepairNotification(applicationContext)
                    return@launch
                }
            }
            recoveryHandler.post {
                if (finalStopRequested ||
                    !VpnMonitoringExpectation.isExpected(this@VidiVpnService) ||
                    lifecycle.serviceStopped ||
                    lifecycle.currentRuntime()?.active == true
                ) {
                    return@post
                }
                startVpn()
            }
        }
    }

    private suspend fun readRecoverySnapshot(): VpnRecoverySnapshot {
        val deviceId = deviceStore.deviceIdFlow.first()
        val monitoringExpected = VpnMonitoringExpectation.isExpected(this) &&
            !deviceStore.devModeFlow.first()
        return VpnRecoverySnapshot(
            enrolled = !deviceId.isNullOrEmpty(),
            monitoringExpected = monitoringExpected,
            vpnConsentGranted = if (monitoringExpected) {
                vpnConsentGranted(this)
            } else {
                false
            },
            vpnActive = connectionState.value,
        )
    }

    private fun cancelScheduledTunnelRecovery() {
        tunnelRecoveryRunnable?.let(recoveryHandler::removeCallbacks)
        tunnelRecoveryRunnable = null
    }

    private fun cancelRecoveryCallbacks() {
        promptRecoveryRunnable?.let(recoveryHandler::removeCallbacks)
        promptRecoveryRunnable = null
        cancelScheduledTunnelRecovery()
    }

    private fun onEstablishmentFailure() {
        if (vpnConsentGranted(this)) {
            val now = SystemClock.elapsedRealtime()
            val delay = recoveryCoordinator.recordFailure(now)
            scheduleTunnelRecovery(delay)
            VpnRecoveryWorker.schedule(applicationContext, delay)
            showRepairNotificationOnce(
                this,
                R.string.vpn_repair_notification_restricted_text,
            )
        } else {
            showConsentRepairNotification(this)
        }
        HeartbeatWorker.triggerNow(applicationContext)
    }

    private fun onEstablishmentSuccess() {
        cancelScheduledTunnelRecovery()
        VpnRecoveryWorker.cancel(this)
        recoveryCoordinator.recordSuccessfulEstablishment()
        _connectionState.value = true
        (getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager)
            .cancel(VPN_REPAIR_NOTIFICATION_ID)
    }

    private fun startVpn() {
        if (finalStopRequested ||
            !VpnMonitoringExpectation.isExpected(this) ||
            lifecycle.serviceStopped ||
            lifecycle.currentRuntime()?.active == true
        ) return

        val exclusions = StealthVpnPolicy.builderExclusions(
            stealthActive = cachedStealthActive,
            hiddenPackages = cachedHiddenPackages,
            selfPackage = packageName,
        )

        val vpnInterface = establishTunnel(ipv6 = true, exclusions)
            ?: establishTunnel(ipv6 = false, exclusions)
        if (vpnInterface == null) {
            Log.e("VidiVpn", "VPN interface establishment returned null")
            _connectionState.value = false
            onEstablishmentFailure()
            return
        }

        val runtime = lifecycle.newTunnel(ParcelTunnelFd(vpnInterface))
        runtime.markActive()
        onEstablishmentSuccess()
        HeartbeatWorker.triggerNow(applicationContext)
        registerUserSwitchReceiver()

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
            Log.e("VidiVpn", "VPN establishment failed (ipv6=$ipv6)", e)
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
     * TUN arrival is the ordering boundary for browser-aware DNS. The reader
     * performs only local parsing/classification, freezes metadata onto the
     * work item, then hands network I/O to the concurrent worker pool.
     */
    private fun readPackets(runtime: VpnTunnelRuntime) {
        val inputStream = runtime.openReader()
        val buffer = ByteArray(VpnWorkerPolicy.READ_BUFFER_SIZE)

        try {
            while (runtime.active) {
                val length = try {
                    inputStream.read(buffer)
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    if (runtime.active) {
                        Log.e("VidiVpn", "Error reading packet", e)
                        handleUnexpectedTunnelTermination(runtime)
                    }
                    return
                }
                if (length <= 0) {
                    handleUnexpectedTunnelTermination(runtime)
                    return
                }

                try {
                    val packet = buffer.copyOf(length)
                    when (val action = DnsPacketClassifier.classify(packet)) {
                        is DnsPacketAction.ForwardDns -> {
                            val browserMetadata = runCatching {
                                DnsPacketClassifier.dnsPayload(action)
                                    ?.let(DnsQuestionNameExtractor::hostnameFromQuery)
                                    ?.let(browserAwareDnsClassifier::observe)
                            }.getOrNull()
                            val annotated = action.copy(browserMetadata = browserMetadata)
                            if (!runtime.channel.trySend(annotated).isSuccess && BuildConfig.DEBUG) {
                                Log.d("VidiVpn", "DNS queue full; dropping newest query")
                            }
                        }
                        is DnsPacketAction.RejectTcp -> {
                            val ihl = ipHeaderLen(packet)
                            runtime.write(
                                buildTcpReset(
                                    packet,
                                    ihl,
                                    srcPort(packet, ihl),
                                    dstPort(packet, ihl),
                                ),
                            )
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
                } catch (e: CancellationException) {
                    throw e
                } catch (e: Exception) {
                    Log.e("VidiVpn", "Error processing packet", e)
                }
            }
        } finally {
            runCatching { inputStream.close() }
        }
    }

    private fun handleUnexpectedTunnelTermination(runtime: VpnTunnelRuntime) {
        if (finalStopRequested || !runtime.active) return
        if (!lifecycle.stopTunnelIfCurrent(runtime)) return
        _connectionState.value = false
        schedulePromptRecovery()
        HeartbeatWorker.triggerNow(applicationContext)
        showRepairNotificationOnce(
            applicationContext,
            R.string.vpn_repair_notification_revoke_text,
        )
    }

    private fun ipHeaderLen(packet: ByteArray): Int = (packet[0].toInt() and 0x0F) * 4

    private fun srcPort(packet: ByteArray, headerOffset: Int): Int =
        ((packet[headerOffset].toInt() and 0xFF) shl 8) or (packet[headerOffset + 1].toInt() and 0xFF)

    private fun dstPort(packet: ByteArray, headerOffset: Int): Int =
        ((packet[headerOffset + 2].toInt() and 0xFF) shl 8) or (packet[headerOffset + 3].toInt() and 0xFF)

    private fun dnsPayloadOf(packet: ByteArray, ihl: Int): ByteArray =
        packet.copyOfRange(ihl + 8, packet.size)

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
                val responsePayload = dnsFailOpenController.handleUserDns(
                    dnsPayload,
                    forward.browserMetadata,
                )
                val responsePacket = when {
                    version == 6 -> buildDnsResponseV6(
                        original = packet,
                        srcPort = srcPort(packet, headerOffset),
                        dstPort = dstPort(packet, headerOffset),
                        dnsResponse = responsePayload ?: failClosedResponse(dnsPayload),
                    )
                    else -> buildDnsResponse(
                        original = packet,
                        ihl = headerOffset,
                        srcPort = srcPort(packet, headerOffset),
                        dstPort = dstPort(packet, headerOffset),
                        dnsResponse = responsePayload ?: failClosedResponse(dnsPayload),
                    )
                }
                runtime.write(responsePacket)
            } catch (e: kotlinx.coroutines.CancellationException) {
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

    private fun buildTcpReset(
        original: ByteArray, ihl: Int, srcPort: Int, dstPort: Int
    ): ByteArray = PacketBuilder.buildTcpReset(original, ihl, srcPort, dstPort)

    private fun buildIcmpPortUnreachable(original: ByteArray, ihl: Int): ByteArray =
        PacketBuilder.buildIcmpPortUnreachable(original, ihl)

    override fun onRevoke() {
        // Android may invoke onRevoke off the main thread. Serialize tunnel
        // and service lifecycle mutations with onStartCommand and recovery.
        val revokeRunnable = Runnable {
            if (lifecycle.serviceStopped) return@Runnable
            runVpnRevokeActions(
                stopVpn = ::stopTunnel,
                scheduleHeartbeat = { HeartbeatWorker.triggerNow(applicationContext) },
                scheduleRecovery = {
                    schedulePromptRecovery()
                },
                showRepairNotification = {
                    showRepairNotificationOnce(
                        applicationContext,
                        R.string.vpn_repair_notification_revoke_text,
                    )
                },
                finalShutdown = finalStopRequested ||
                    !VpnMonitoringExpectation.isExpected(this),
                stopService = ::stopSelf,
            )
        }
        if (Looper.myLooper() == Looper.getMainLooper()) {
            revokeRunnable.run()
        } else {
            recoveryHandler.post(revokeRunnable)
        }
    }

    private fun stopTunnel() {
        cancelScheduledTunnelRecovery()
        appBlockMonitor.stopMonitoring()
        unregisterUserSwitchReceiver()
        lifecycle.stopTunnel()
        _connectionState.value = false
    }

    private fun stopVpn() {
        stopTunnel()
        unregisterBrowserPackageReceiver()
        appBlockMonitor.stop()
        foregroundAppTracker.stop()
        dnsFailOpenController.stop()
        lifecycle.stopService()
        scope.cancel()
        stopForeground(true)
        stopSelf()
    }

    private fun refreshBrowserPackagesAsync() {
        scope.launch(Dispatchers.IO) {
            browserPackageRegistry.refresh()
        }
    }

    private fun registerBrowserPackageReceiver() {
        if (browserPackageReceiverRegistered) return
        runCatching {
            ContextCompat.registerReceiver(
                this,
                browserPackageReceiver,
                browserPackageIntentFilter(),
                // Package broadcasts originate from the system, outside Vidi.
                ContextCompat.RECEIVER_EXPORTED,
            )
            browserPackageReceiverRegistered = true
        }.onFailure { failure ->
            Log.w("VidiVpn", "Failed to register browser package receiver", failure)
        }
    }

    private fun unregisterBrowserPackageReceiver() {
        if (!browserPackageReceiverRegistered) return
        runCatching { unregisterReceiver(browserPackageReceiver) }
            .onFailure { failure ->
                Log.w("VidiVpn", "Failed to unregister browser package receiver", failure)
            }
        browserPackageReceiverRegistered = false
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
        val shouldReportUnexpectedLoss = !finalStopRequested &&
            VpnMonitoringExpectation.isExpected(this)
        if (activeService === this) activeService = null
        cancelRecoveryCallbacks()
        if (shouldReportUnexpectedLoss) {
            recoveryCoordinator.abandonPromptRecovery()
        }
        if (::connectivityManager.isInitialized) {
            runCatching { connectivityManager.unregisterNetworkCallback(networkCallback) }
        }
        stopVpn()
        if (shouldReportUnexpectedLoss) {
            _connectionState.value = false
            HeartbeatWorker.triggerNow(applicationContext)
        }
        super.onDestroy()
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
