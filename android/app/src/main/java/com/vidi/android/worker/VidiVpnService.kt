package com.vidi.android.worker

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.ProxyInfo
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
        private val reconciliationMutex = kotlinx.coroutines.sync.Mutex()
        @Volatile
        private var activeService: VidiVpnService? = null

        internal fun isServicePresent(): Boolean = activeService?.let {
            !it.lifecycle.serviceStopped && !it.finalStopRequested
        } == true

        internal fun isDnsControllerRunning(): Boolean = activeService?.let {
            it.dnsControllerStarted && !it.lifecycle.serviceStopped && !it.finalStopRequested
        } == true

        /**
         * Forces an immediate Vidi DoH probe on the running DNS controller.
         * Returns the typed probe result, or null when no controller is
         * running; this deliberately does not restart the VPN, because a
         * teacher DNS retry must not change tunnel lifecycle.
         */
        internal suspend fun forceImmediateDnsProbe(): ForcedDnsProbeResult? {
            val service = activeService?.takeIf { isDnsControllerRunning() } ?: return null
            return service.dnsFailOpenController.forceProbeNow()
        }

        internal fun verifyAlwaysOn() {
            val service = activeService ?: return
            if (Build.VERSION.SDK_INT < 29 || !service.lifecycle.isTunnelActive) return
            runCatching {
                val alwaysOn = service.isAlwaysOn
                val lockdown = service.isLockdownEnabled
                VpnResilienceStore.update(service) { it.copy(
                    always_on_last_verified = alwaysOn, lockdown_last_verified = lockdown,
                    observation_available = true,
                    verified_at_ms = System.currentTimeMillis(),
                    always_on_state = if (alwaysOn) "enabled" else "disabled",
                ) }
            }.onFailure { VpnResilienceStore.update(service) { it.copy(observation_available = false) } }
        }

        /** Starts monitoring from an intentional Vidi/UI request. */
        fun startMonitoring(context: Context) {
            VpnMonitoringExpectation.setExpected(context, true)
            val app = context.applicationContext
            CoroutineScope(SupervisorJob() + Dispatchers.IO).launch { reconcile(app, "app_foreground") }
        }

        /** Restarts the tunnel from an intentional diagnostic/UI request. */
        fun restartMonitoring(context: Context) {
            VpnMonitoringExpectation.setExpected(context, true)
            val service = activeService?.takeIf { isServicePresent() }
            if (service == null) {
                startMonitoring(context)
            } else {
                service.recoveryHandler.post {
                    service.stopTunnel()
                    service.requestTunnelRecoveryNow()
                }
            }
        }

        /** Explicit Vidi shutdown; this must survive future watchdog runs. */
        fun stopMonitoring(context: Context) {
            markMonitoringNotExpected(context)
            context.applicationContext.stopService(Intent(context, VidiVpnService::class.java))
        }

        /** Confirm the effective tunnel before acknowledging developer state. */
        suspend fun applyDeveloperSettings(context: Context, settings: com.vidi.android.data.api.DevSettings) {
            if (settings.dev_mode) {
                stopMonitoring(context)
                kotlinx.coroutines.withTimeout(15_000) {
                    while (connectionState.value) kotlinx.coroutines.delay(50)
                }
                return
            }
            val expected = installedDeveloperExclusions(context, settings.stealth_mode, settings.hidden_packages.toSet())
            val active = activeService
            if (active != null && connectionState.value && active.appliedDeveloperExclusions == expected) return
            active?.let {
                it.cachedStealthActive = settings.stealth_mode
                it.cachedHiddenPackages = settings.hidden_packages.toSet()
            }
            restartMonitoring(context)
            kotlinx.coroutines.withTimeout(15_000) {
                while (!connectionState.value || activeService?.appliedDeveloperExclusions != expected) {
                    kotlinx.coroutines.delay(50)
                    // A newly created service may initially see old collector values.
                    // Reapply only once it has established with the wrong snapshot.
                    activeService?.let { service ->
                        if (connectionState.value && service.appliedDeveloperExclusions != expected) {
                            service.cachedStealthActive = settings.stealth_mode
                            service.cachedHiddenPackages = settings.hidden_packages.toSet()
                            restartMonitoring(context)
                        }
                    }
                }
            }
        }

        private fun installedDeveloperExclusions(context: Context, stealth: Boolean, packages: Set<String>): Set<String> =
            StealthVpnPolicy.builderExclusions(stealth, packages, context.packageName).filterTo(mutableSetOf()) { pkg ->
                try {
                    context.packageManager.getApplicationInfo(pkg, android.content.pm.PackageManager.ApplicationInfoFlags.of(0))
                    true
                } catch (_: android.content.pm.PackageManager.NameNotFoundException) { false }
            }

        internal fun markMonitoringNotExpected(context: Context) {
            VpnMonitoringExpectation.setExpected(context, false)
            VpnRecoveryWorker.cancel(context)
            recoveryCoordinator.cancelAutomaticRecovery()
            activeService?.cancelRecoveryCallbacks()
            VpnResilienceStore.update(context) { it.copy(monitoring_expected = false,
                outage_since_ms = null, healthy_since_ms = null, retry_at_ms = 0,
                repeated_interruptions = false, possible_vpn_conflict = false, interruptions = emptyList()) }
        }

        /** All lifecycle, worker and authenticated teacher triggers enter this controller. */
        internal suspend fun reconcile(context: Context, reason: String): String {
            reconciliationMutex.lock()
            try {
                val app = context.applicationContext
                val store = DeviceStore(app)
                val enrolled = !store.deviceIdFlow.first().isNullOrEmpty()
                val expected = VpnMonitoringExpectation.isExpected(app) && !store.devModeFlow.first()
                val active = isServicePresent() && connectionState.value
                VpnResiliencePolicy.stopOutcome(enrolled, expected, active)?.let { return it }
                val now = System.currentTimeMillis()
                if (!isServicePresent()) {
                    VpnResilienceStore.update(app) { it.serviceLost(now) }
                }
                var persisted = VpnResilienceStore.read(app)
                // Do not mistake our just-closed VPN network, still visible to ConnectivityManager,
                // for a replacement. Only observe conflict evidence after a settled down interval.
                if (VpnResiliencePolicy.canObserveConflict(active, persisted.outage_since_ms, now)) {
                    val anotherVpn = runCatching {
                        val manager = app.getSystemService(ConnectivityManager::class.java)
                        manager.allNetworks.any { manager.getNetworkCapabilities(it)?.hasTransport(NetworkCapabilities.TRANSPORT_VPN) == true }
                    }.getOrDefault(false)
                    if (anotherVpn) persisted = VpnResilienceStore.update(app) { it.copy(possible_vpn_conflict = true) }
                }
                if (!isServicePresent() && persisted.background_restricted) {
                    if (!VpnResiliencePolicy.permittedOpportunity(reason)) return "background_start_restricted"
                    // A new permitted opportunity can retry a platform restriction without erasing loss backoff.
                    persisted = VpnResilienceStore.update(app) { it.copy(background_restricted = false,
                        retry_at_ms = if (it.repeated_interruptions) it.retry_at_ms else 0) }
                }
                if (now < persisted.retry_at_ms) {
                    if (!isServicePresent()) VpnRecoveryWorker.schedule(app, persisted.retry_at_ms - now)
                    return "recovering"
                }
                // prepare() is deliberate recovery, only while down; never passive health collection.
                val consent = vpnConsentGranted(app)
                val snapshot = VpnRecoverySnapshot(enrolled, expected, consent, active)
                val service = activeService?.takeIf { isServicePresent() }
                val result = if (service != null) {
                    service.requestRecovery(snapshot, prompt = false)
                } else {
                    dispatchMissingVpnServiceRecovery(recoveryCoordinator, snapshot, SystemClock.elapsedRealtime(),
                        startService = {
                            VpnResilienceStore.update(app) { it.copy(retry_at_ms = now + 10_000) }
                            ContextCompat.startForegroundService(app, Intent(app, VidiVpnService::class.java).setAction("RECOVER_SERVICE"))
                        },
                        showConsentRepair = { showConsentRepairNotification(app) },
                        onFailure = { failure, delay ->
                            VpnResilienceStore.update(app) { it.copy(retry_at_ms = now + maxOf(delay, 60_000L),
                                background_restricted = failure == "background_start_restricted") }
                            showRepairNotificationOnce(app, R.string.vpn_repair_notification_restricted_text)
                            if (failure != "background_start_restricted") VpnRecoveryWorker.schedule(app, maxOf(delay, 60_000L))
                        },
                    )
                }
                if (result == "recovering" && !isServicePresent()) {
                    VpnRecoveryWorker.schedule(app, recoveryCoordinator.remainingDelayMs(SystemClock.elapsedRealtime()))
                }
                if (result != "recovering") VpnResilienceStore.event(app, reason, result)
                return result
            } finally {
                reconciliationMutex.unlock()
            }
        }

        private fun vpnConsentGranted(context: Context): Boolean = runCatching {
            (VpnService.prepare(context) == null).also { granted ->
                VpnResilienceStore.update(context) { it.copy(consent = if (granted) "granted" else "required") }
            }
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
    @Volatile private var appliedDeveloperExclusions: Set<String>? = null
    @Volatile private var cachedFullTunnel = false
    @Volatile private var appliedFullTunnel: Boolean? = null
    private val fullTunnelProxy by lazy {
        FullTunnelProxy(
            tunnelUrl = VpnRoutingPolicy.tunnelEndpoint(BuildConfig.API_BASE_URL),
            deviceToken = { cachedDeviceId },
        )
    }
    private lateinit var connectivityManager: ConnectivityManager
    private val browserPackageRegistry by lazy { BrowserPackageRegistry(packageManager) }
    private val enforcementRuntime by lazy { EnforcementRuntime.get(this) }
    private val browserAwareDnsClassifier by lazy {
        BrowserAwareDnsClassifier(
            foregroundSnapshot = enforcementRuntime.foreground::dnsSnapshot,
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
    private val underlyingNetworkTracker by lazy {
        UnderlyingNetworkTracker(connectivityManagerForController)
    }
    @Volatile
    private var dnsControllerStarted = false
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
            networkProvider = underlyingNetworkTracker,
            breaker = DnsCircuitBreaker(
                MonotonicClock { SystemClock.elapsedRealtime() },
                validatedInternetAvailable = underlyingNetworkTracker::hasValidatedPhysicalInternet,
                requireOpenConfirmation = true,
            ),
            scope = scope,
            onProtectionChanged = { controller ->
                updateDnsProtectionState(controller.currentProtection())
                HeartbeatWorker.triggerNow(applicationContext)
            },
            localIdentityPresent = { cachedDeviceId != null },
            onFullStop = { dnsFallbackResolver.close() },
            validatedInternetAvailable = underlyingNetworkTracker::hasValidatedPhysicalInternet,
            internetReachable = InternetReachabilityCheck(underlyingNetworkTracker)::isInternetReachable,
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
            dnsFailOpenController.refreshValidatedInternet()
            val now = SystemClock.elapsedRealtime()
            if (now - lastRecoveryCheckinAt < NETWORK_CHECKIN_DEBOUNCE_MS) return
            lastRecoveryCheckinAt = now
            HeartbeatWorker.triggerNow(applicationContext)
        }

        override fun onCapabilitiesChanged(network: Network, capabilities: NetworkCapabilities) {
            // Validation can appear or disappear on the current network
            // without an available/lost transition; react to that edge.
            dnsFailOpenController.refreshValidatedInternet()
        }

        override fun onLost(network: Network) {
            dnsFailOpenController.onNetworkChange()
            dnsFailOpenController.refreshValidatedInternet()
        }
    }

    override fun onCreate() {
        super.onCreate()
        VpnResilienceStore.update(this) { previous ->
            if (previous.tunnel_active && VpnMonitoringExpectation.isExpected(this)) {
                previous.interrupted(System.currentTimeMillis(), "service_lost")
            } else previous
        }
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
        scope.launch {
            deviceStore.fullTunnelFlow.collect { enabled ->
                cachedFullTunnel = enabled
                // The proxy is part of the VPN configuration, so a change
                // needs the tunnel re-established.
                if (_connectionState.value && appliedFullTunnel != null && appliedFullTunnel != enabled) {
                    recoveryHandler.post {
                        stopTunnel()
                        requestTunnelRecoveryNow()
                    }
                }
            }
        }
        registerBrowserPackageReceiver()
        refreshBrowserPackagesAsync()
        EnforcementRuntime.get(this)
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

        try {
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
                startForeground(1, createNotification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
            } else {
                startForeground(1, createNotification())
            }
        } catch (exception: RuntimeException) {
            VpnResilienceStore.event(this, "foreground_promotion", VpnResiliencePolicy.classifyStartFailure(exception))
            VpnResilienceStore.update(this) { it.copy(retry_at_ms = System.currentTimeMillis() + 60_000,
                background_restricted = VpnResiliencePolicy.classifyStartFailure(exception) == "background_start_restricted") }
            showRepairNotificationOnce(this, R.string.vpn_repair_notification_restricted_text)
            stopSelf()
            return START_NOT_STICKY
        }

        if (intent?.action == "RESTART") {
            stopTunnel()
            requestTunnelRecoveryNow()
            return START_STICKY
        }

        dnsFailOpenController.start()
        dnsControllerStarted = true
        updateDnsProtectionState(dnsFailOpenController.currentProtection())

        // START_STICKY/system Always-on must revalidate identity and authorized stops too.
        requestTunnelRecoveryNow(serviceLeaseGranted = intent?.action == "RECOVER_SERVICE")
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
    ): String {
        VpnResiliencePolicy.stopOutcome(snapshot.enrolled, snapshot.monitoringExpected, snapshot.vpnActive)?.let { return it }
        val remaining = VpnResilienceStore.read(this).retry_at_ms - System.currentTimeMillis()
        if (remaining > 0) {
            if (prompt) recoveryCoordinator.abandonPromptRecovery()
            scheduleTunnelRecovery(remaining)
            return "recovering"
        }
        val now = SystemClock.elapsedRealtime()
        val action = if (prompt) {
            recoveryCoordinator.requestPromptRecovery(snapshot, now)
        } else {
            recoveryCoordinator.requestWatchdogRecovery(snapshot, now)
        }
        return when (action) {
            VpnRecoveryAction.NONE -> "recovering"
            VpnRecoveryAction.SHOW_REPAIR -> {
                showConsentRepairNotification(applicationContext)
                "consent_required"
            }
            VpnRecoveryAction.START_TUNNEL -> {
                VpnResilienceStore.event(this, "live_recovery", "tunnel_recovery_requested")
                requestTunnelRecoveryNow()
                "tunnel_recovery_requested"
            }
        }
    }

    /**
     * Revalidates all automatic-recovery gates before entering the existing
     * tunnel establishment path. The final active-runtime check is performed
     * on the service handler immediately before startVpn() to prevent races.
     */
    private fun requestTunnelRecoveryNow(serviceLeaseGranted: Boolean = false) {
        cancelScheduledTunnelRecovery()
        scope.launch(Dispatchers.IO) {
            val snapshot = readRecoverySnapshot()
            when {
                !snapshot.enrolled || !snapshot.monitoringExpected -> {
                    recoveryHandler.post { finalStopRequested = true; stopVpn() }
                    return@launch
                }
                snapshot.vpnActive -> return@launch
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
                val health = VpnResilienceStore.read(this@VidiVpnService)
                if (!serviceLeaseGranted && health.retry_at_ms > System.currentTimeMillis()) {
                    scheduleTunnelRecovery(health.retry_at_ms - System.currentTimeMillis())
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
            vpnConsentGranted = if (monitoringExpected && !deviceId.isNullOrEmpty() && !connectionState.value &&
                VpnResilienceStore.read(this).retry_at_ms <= System.currentTimeMillis()) {
                vpnConsentGranted(this)
            } else {
                VpnResilienceStore.read(this).consent == "granted"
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
            VpnResilienceStore.update(this) { it.copy(retry_at_ms = System.currentTimeMillis() + delay) }
            VpnResilienceStore.event(this, "establishment", "failed", delay)
            scheduleTunnelRecovery(delay)
            VpnRecoveryWorker.schedule(applicationContext, delay)
            showRepairNotificationOnce(
                this,
                R.string.vpn_repair_notification_restricted_text,
            )
        } else {
            VpnResilienceStore.event(this, "establishment", "consent_required")
            showConsentRepairNotification(this)
        }
        HeartbeatWorker.triggerNow(applicationContext)
    }

    private fun onEstablishmentSuccess() {
        cancelScheduledTunnelRecovery()
        VpnRecoveryWorker.cancel(this)
        recoveryCoordinator.recordSuccessfulEstablishment()
        _connectionState.value = true
        VpnResilienceStore.update(this) { it.established(System.currentTimeMillis()) }
        verifyAlwaysOn()
        VpnResilienceStore.event(this, "establishment", "recovered")
        (getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager)
            .cancel(VPN_REPAIR_NOTIFICATION_ID)
    }

    private fun startVpn() {
        if (finalStopRequested ||
            !VpnMonitoringExpectation.isExpected(this) ||
            lifecycle.serviceStopped ||
            lifecycle.currentRuntime()?.active == true
        ) return

        val exclusions = installedDeveloperExclusions(this, cachedStealthActive, cachedHiddenPackages)
        val fullTunnel = cachedFullTunnel
        val proxyPort = if (fullTunnel) {
            runCatching { fullTunnelProxy.start() }
                .onFailure { Log.e("VidiVpn", "Full-tunnel proxy failed to start", it) }
                .getOrNull()
        } else {
            fullTunnelProxy.stop()
            null
        }

        val vpnInterface = establishTunnel(ipv6 = true, exclusions, proxyPort)
            ?: establishTunnel(ipv6 = false, exclusions, proxyPort)
        if (vpnInterface != null) {
            appliedDeveloperExclusions = exclusions
            appliedFullTunnel = fullTunnel
        }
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
        enforcementRuntime.setVpnMonitoring(true)
        runtime.setReader(runtime.scope.launch {
            readPackets(runtime)
        })
    }

    private fun establishTunnel(
        ipv6: Boolean,
        exclusions: Set<String>,
        proxyPort: Int? = null,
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
            // Full-tunnel mode: apps on the VPN network send web traffic to
            // the local proxy, which carries it to the Vidi server.
            proxyPort?.let {
                builder.setHttpProxy(
                    ProxyInfo.buildDirectProxy(
                        VpnRoutingPolicy.LOCAL_PROXY_HOST,
                        it,
                        VpnRoutingPolicy.LOCAL_PROXY_EXCLUSIONS,
                    ),
                )
            }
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
        recordInterruption("unexpected_tunnel_end")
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
                stopVpn = {
                    stopTunnel()
                    if (!finalStopRequested && VpnMonitoringExpectation.isExpected(this)) recordInterruption("revoked_or_replaced")
                },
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
        enforcementRuntime.setVpnMonitoring(false)
        unregisterUserSwitchReceiver()
        lifecycle.stopTunnel()
        _connectionState.value = false
        VpnResilienceStore.update(this) { it.copy(tunnel_active = false, healthy_since_ms = null,
            observation_available = false, always_on_state = "not_currently_verified") }
    }

    private fun recordInterruption(reason: String) {
        // Revoke alone is not evidence of another VPN. Reconciliation observes settled network state later.
        VpnResilienceStore.update(this) { it.interrupted(System.currentTimeMillis(), reason) }
        VpnResilienceStore.event(this, reason, "recovering")
    }

    private fun stopVpn() {
        stopTunnel()
        fullTunnelProxy.stop()
        unregisterBrowserPackageReceiver()
        dnsControllerStarted = false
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
            recordInterruption("service_lost")
            VpnRecoveryWorker.schedule(applicationContext, 2_000)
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
