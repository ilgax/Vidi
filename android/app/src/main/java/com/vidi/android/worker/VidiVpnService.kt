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
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockActivity
import android.app.PendingIntent
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.xbill.DNS.Message
import java.io.FileInputStream
import java.io.FileOutputStream
import java.nio.ByteBuffer

class VidiVpnService : VpnService() {
    companion object {
        private val _connectionState = MutableStateFlow(false)
        val connectionState: StateFlow<Boolean> = _connectionState.asStateFlow()
        private const val NETWORK_CHECKIN_DEBOUNCE_MS = 30_000L
    }

    private var vpnInterface: ParcelFileDescriptor? = null
    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private var packetLoopRunning = false
    private lateinit var connectivityManager: ConnectivityManager
    @Volatile
    private var lastRecoveryCheckinAt = 0L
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

    @Volatile
    private var cachedDevMode: Boolean = false

    override fun onCreate() {
        super.onCreate()
        createNotificationChannel()
        connectivityManager = getSystemService(ConnectivityManager::class.java)
        connectivityManager.registerDefaultNetworkCallback(networkCallback)
        scope.launch {
            DeviceStore(this@VidiVpnService).devModeFlow.collect { cachedDevMode = it }
        }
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
                .setBlocking(false)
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
        val buffer = ByteBuffer.allocate(32767)

        while (packetLoopRunning && isActive) {
            try {
                val length = inputStream.read(buffer.array())
                if (length > 0) {
                    buffer.limit(length)
                    handlePacket(buffer.array().copyOf(length), outputStream)
                    buffer.clear()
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
                    val dnsMsg = Message(dnsPayload)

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
        val deviceStore = DeviceStore(this)
        val deviceId = deviceStore.deviceIdFlow.first() ?: return null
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
        // Read cached dev-mode state instead of runBlocking on the main thread.
        val isDevMode = cachedDevMode
        if (!isDevMode) {
            val intent = Intent(this, LockActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
                putExtra("until", "indefinite")
                putExtra("message", getString(R.string.vpn_revoke_message))
            }
            
            val pendingIntent = PendingIntent.getActivity(
                this,
                0,
                intent,
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT
            )

            val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                val channel = NotificationChannel(
                    "vidi_lock_channel",
                    "Lock Screen",
                    NotificationManager.IMPORTANCE_HIGH
                )
                manager.createNotificationChannel(channel)
            }

            val notification = NotificationCompat.Builder(this, "vidi_lock_channel")
                .setContentTitle(getString(R.string.focus_mode_active))
                .setSmallIcon(android.R.drawable.ic_secure)
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setContentIntent(pendingIntent)
                .setFullScreenIntent(pendingIntent, true)
                .setAutoCancel(false)
                .build()

            manager.notify(LockNotification.VPN_REVOKE_LOCK_ID, notification)
        }
        stopVpn()
    }

    private fun stopVpn() {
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

    override fun onDestroy() {
        runCatching { connectivityManager.unregisterNetworkCallback(networkCallback) }
        super.onDestroy()
        stopVpn()
    }

    private fun createNotificationChannel() {
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
            val channel = NotificationChannel(
                "vidi_vpn",
                "Monitoring Service",
                NotificationManager.IMPORTANCE_LOW
            )
            val manager = getSystemService(Context.NOTIFICATION_SERVICE) as NotificationManager
            manager.createNotificationChannel(channel)
        }
    }

    private fun createNotification(): Notification {
        return NotificationCompat.Builder(this, "vidi_vpn")
            .setContentTitle(getString(R.string.vpn_notification_title))
            .setContentText(getString(R.string.vpn_notification_text))
            .setSmallIcon(android.R.drawable.ic_secure)
            .setOngoing(true)
            .build()
    }

}
