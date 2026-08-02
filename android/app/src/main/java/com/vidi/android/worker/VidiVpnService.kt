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
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.io.FileInputStream
import java.io.FileOutputStream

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

    private var vpnInterface: ParcelFileDescriptor? = null
    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private val deviceStore by lazy { DeviceStore(this) }
    @Volatile
    private var cachedDeviceId: String? = null
    private var packetLoopRunning = false
    private lateinit var connectivityManager: ConnectivityManager
    @Volatile
    private var lastRecoveryCheckinAt = 0L
    private var userSwitchReceiver: BroadcastReceiver? = null
    private val networkCallback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) {
            val capabilities = connectivityManager.getNetworkCapabilities(network) ?: return
            if (capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN) ||
                !capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            ) {
                return
            }
            val now = SystemClock.elapsedRealtime()
            if (now - lastRecoveryCheckinAt < NETWORK_CHECKIN_DEBOUNCE_MS) return
            lastRecoveryCheckinAt = now
            HeartbeatWorker.triggerNow(applicationContext)
        }
    }

    override fun onCreate() {
        super.onCreate()
        createNotificationChannel()
        scope.launch {
            deviceStore.deviceIdFlow.collect { cachedDeviceId = it }
        }
        connectivityManager = getSystemService(ConnectivityManager::class.java)
        connectivityManager.registerDefaultNetworkCallback(networkCallback)
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == "STOP") {
            stopVpn()
            return START_NOT_STICKY
        }

        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            startForeground(1, createNotification(), ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        } else {
            startForeground(1, createNotification())
        }

        startVpn()
        return START_STICKY
    }

    private fun startVpn() {
        if (vpnInterface != null) return

        try {
            val builder = Builder()
                .setSession(getString(R.string.vpn_session_name))
                .addAddress(VpnRoutingPolicy.CLIENT_ADDRESS, 32)
                .addDnsServer(VpnRoutingPolicy.DNS_ADDRESS)
                .setBlocking(VpnRoutingPolicy.BLOCKING_IO)
                .setMtu(1500)

            VpnRoutingPolicy.routes.forEach { route ->
                builder.addRoute(route.address, route.prefixLength)
            }

            val ourPackage = packageName
            builder.addDisallowedApplication(ourPackage)

            vpnInterface = builder.establish() ?: run {
                Log.e("VidiVpn", "VPN interface establishment returned null")
                _connectionState.value = false
                stopForeground(true)
                stopSelf()
                return
            }
            packetLoopRunning = true
            _connectionState.value = true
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

            scope.launch {
                processPackets()
            }
        } catch (e: Exception) {
            Log.e("VidiVpn", "Failed to start VPN", e)
            stopSelf()
        }
    }

    private suspend fun processPackets() = withContext(Dispatchers.IO) {
        val fd = vpnInterface?.fileDescriptor ?: return@withContext
        val inputStream = FileInputStream(fd)
        val outputStream = FileOutputStream(fd)
        val buffer = ByteArray(32767)

        while (packetLoopRunning && isActive) {
            try {
                val length = inputStream.read(buffer)
                if (length > 0) {
                    handlePacket(buffer.copyOf(length), outputStream)
                }
            } catch (e: Exception) {
                if (packetLoopRunning) {
                    Log.e("VidiVpn", "Error reading packet", e)
                }
            }
        }
    }

    // IPv4-only packet handler. IPv6 is intentionally not configured on the
    // VPN interface (no IPv6 address, DNS, or routes) so the OS keeps IPv6
    // traffic on the physical interface. Any IPv6 packets that still arrive
    // on the TUN fd are silently dropped here.
    // Rationale: Turkish mobile/school networks are overwhelmingly IPv4.
    // Adding IPv6 parsing would require ICMPv6 NDP, different header layout,
    // and a separate test matrix — high risk for near-zero benefit.
    private suspend fun handlePacket(packet: ByteArray, outputStream: FileOutputStream) {
        try {
            val version = (packet[0].toInt() and 0xF0) shr 4
            if (version != 4) {
                if (BuildConfig.DEBUG) Log.d("VidiVpn", "Dropping non-IPv4 packet (version=$version) — IPv6 not supported")
                return
            }

            val ihl = (packet[0].toInt() and 0x0F) * 4
            if (ihl < 20 || ihl > packet.size) return
            val totalLen = ((packet[2].toInt() and 0xFF) shl 8) or (packet[3].toInt() and 0xFF)
            if (totalLen in 1..<ihl) return
            val protocol = packet[9].toInt()
            val srcPort = ((packet[ihl].toInt() and 0xFF) shl 8) or (packet[ihl + 1].toInt() and 0xFF)
            val dstPort = ((packet[ihl + 2].toInt() and 0xFF) shl 8) or (packet[ihl + 3].toInt() and 0xFF)

            when (protocol) {
                17 -> {
                    if (dstPort != 53) {
                        outputStream.write(buildIcmpPortUnreachable(packet, ihl))
                        return
                    }
                    val payloadOffset = ihl + 8
                    val dnsPayload = packet.copyOfRange(payloadOffset, packet.size)
                    val responsePayload = forwardDoH(dnsPayload)
                    if (responsePayload != null) {
                        val responsePacket = buildDnsResponse(packet, ihl, srcPort, dstPort, responsePayload)
                        outputStream.write(responsePacket)
                    } else {
                        Log.w("VidiVpn", "Monitored DNS unavailable; failing closed")
                    }
                }
                6 -> outputStream.write(buildTcpReset(packet, ihl, srcPort, dstPort))
            }
        } catch (e: Exception) {
            Log.e("VidiVpn", "Error parsing packet", e)
        }
    }

    // ── DNS Response Builder ───────────────────────────────────────────────
    // Packet manipulation is delegated to PacketBuilder for unit testability.

    private fun buildDnsResponse(
        original: ByteArray, ihl: Int,
        srcPort: Int, dstPort: Int,
        dnsResponse: ByteArray
    ): ByteArray = PacketBuilder.buildDnsResponse(original, ihl, srcPort, dstPort, dnsResponse)

    private fun swapIpHeader(original: ByteArray, ihl: Int, resp: ByteArray, protocol: Int, totalLen: Int) =
        PacketBuilder.swapIpHeader(original, ihl, resp, protocol, totalLen)

    // Reject TCP queries to the virtual resolver so the caller fails fast
    // instead of waiting for a response that will never arrive.
    private fun buildTcpReset(
        original: ByteArray, ihl: Int, srcPort: Int, dstPort: Int
    ): ByteArray = PacketBuilder.buildTcpReset(original, ihl, srcPort, dstPort)

    private fun tcpChecksum(srcIp: ByteArray, dstIp: ByteArray, tcpHeader: ByteArray): Int =
        PacketBuilder.tcpChecksum(srcIp, dstIp, tcpHeader)

    // Reject non-DNS UDP queries to the virtual resolver with ICMP port unreachable.
    private fun buildIcmpPortUnreachable(original: ByteArray, ihl: Int): ByteArray =
        PacketBuilder.buildIcmpPortUnreachable(original, ihl)

    // ── DNS Forwarding ──────────────────────────────────────────────────────

    private suspend fun forwardDoH(dnsPayload: ByteArray): ByteArray? {
        val deviceId = cachedDeviceId
            ?: deviceStore.deviceIdFlow.first()?.also { cachedDeviceId = it }
            ?: return null
        val baseUrl = com.vidi.android.BuildConfig.API_BASE_URL

        val reqBody = dnsPayload.toRequestBody("application/dns-message".toMediaType())

        val request = Request.Builder()
            .url(VpnRoutingPolicy.endpoint(baseUrl, "dns-query"))
            .post(reqBody)
            .addHeader("X-Device-ID", deviceId)
            .addHeader("Accept", "application/dns-message")
            .build()

        return try {
            ApiClient.okHttpClient.newCall(request).execute().use { response ->
                val contentLength = response.body?.contentLength() ?: -1L
                if (contentLength in 1..Long.MAX_VALUE && contentLength > 65535) {
                    Log.w("VidiVpn", "DoH response too large (content-length=$contentLength)")
                    return null
                }
                if (response.isSuccessful) {
                    val bytes = response.body?.bytes()
                    if (bytes != null && bytes.size > 65535) {
                        Log.w("VidiVpn", "DoH response exceeded 65535 byte limit (${bytes.size} bytes)")
                        return null
                    }
                    bytes
                } else {
                    null
                }
            }
        } catch (e: Exception) {
            Log.e("VidiVpn", "DoH request failed", e)
            null
        }
    }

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

    private fun stopVpn() {
        unregisterUserSwitchReceiver()
        packetLoopRunning = false
        _connectionState.value = false
        scope.cancel()
        try {
            vpnInterface?.close()
        } catch (e: Exception) {
            Log.e("VidiVpn", "Error closing VPN interface", e)
        }
        vpnInterface = null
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
