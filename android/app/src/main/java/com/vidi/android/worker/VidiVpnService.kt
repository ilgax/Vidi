package com.vidi.android.worker

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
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
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.xbill.DNS.Message
import java.io.FileInputStream
import java.io.FileOutputStream
import java.net.DatagramPacket
import java.net.DatagramSocket
import java.net.InetAddress
import java.nio.ByteBuffer

class VidiVpnService : VpnService() {

    private var vpnInterface: ParcelFileDescriptor? = null
    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private var isRunning = false

    @Volatile
    private var cachedDevMode: Boolean = false

    override fun onCreate() {
        super.onCreate()
        createNotificationChannel()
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

            builder.addAddress(VpnRoutingPolicy.CLIENT_ADDRESS_V6, 128)
            builder.addDnsServer(VpnRoutingPolicy.DNS_ADDRESS_V6)

            VpnRoutingPolicy.routes.forEach { route ->
                builder.addRoute(route.address, route.prefixLength)
            }
            VpnRoutingPolicy.routesV6.forEach { route ->
                builder.addRoute(route.address, route.prefixLength)
            }

            val ourPackage = packageName
            builder.addDisallowedApplication(ourPackage)

            vpnInterface = builder.establish()
            isRunning = true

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

        while (isRunning && isActive) {
            try {
                val length = inputStream.read(buffer.array())
                if (length > 0) {
                    buffer.limit(length)
                    handlePacket(buffer.array().copyOf(length), outputStream)
                    buffer.clear()
                }
            } catch (e: Exception) {
                if (isRunning) {
                    Log.e("VidiVpn", "Error reading packet", e)
                }
            }
        }
    }

    private suspend fun handlePacket(packet: ByteArray, outputStream: FileOutputStream) {
        try {
            val version = (packet[0].toInt() and 0xF0) shr 4
            if (version != 4) {
                if (BuildConfig.DEBUG) Log.d("VidiVpn", "Dropping unhandled IP packet (version=$version)")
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

                    val responsePayload = forwardDoH(dnsPayload) ?: forwardDnsUdp(dnsPayload)
                    if (responsePayload != null) {
                        val responsePacket = buildDnsResponse(packet, ihl, srcPort, dstPort, responsePayload)
                        outputStream.write(responsePacket)
                    }
                }
                6 -> outputStream.write(buildTcpReset(packet, ihl, srcPort, dstPort))
            }
        } catch (e: Exception) {
            Log.e("VidiVpn", "Error parsing packet", e)
        }
    }

    // ── DNS Response Builder ───────────────────────────────────────────────

    private fun buildDnsResponse(
        original: ByteArray, ihl: Int,
        srcPort: Int, dstPort: Int,
        dnsResponse: ByteArray
    ): ByteArray {
        val respSize = ihl + 8 + dnsResponse.size
        val resp = ByteArray(respSize)
        swapIpHeader(original, ihl, resp, 17, respSize)

        // UDP header
        resp[ihl] = ((dstPort shr 8) and 0xFF).toByte()
        resp[ihl + 1] = (dstPort and 0xFF).toByte()
        resp[ihl + 2] = ((srcPort shr 8) and 0xFF).toByte()
        resp[ihl + 3] = (srcPort and 0xFF).toByte()
        val udpLen = 8 + dnsResponse.size
        resp[ihl + 4] = ((udpLen shr 8) and 0xFF).toByte()
        resp[ihl + 5] = (udpLen and 0xFF).toByte()
        resp[ihl + 6] = 0; resp[ihl + 7] = 0

        System.arraycopy(dnsResponse, 0, resp, ihl + 8, dnsResponse.size)
        return resp
    }

    private fun ipChecksum(header: ByteArray): Int {
        var sum = 0
        for (i in header.indices step 2) {
            val hi = (header[i].toInt() and 0xFF) shl 8
            val lo = if (i + 1 < header.size) header[i + 1].toInt() and 0xFF else 0
            sum += hi or lo
        }
        while ((sum shr 16) > 0) sum = (sum and 0xFFFF) + (sum shr 16)
        return sum.inv() and 0xFFFF
    }

    private fun swapIpHeader(original: ByteArray, ihl: Int, resp: ByteArray, protocol: Int, totalLen: Int) {
        System.arraycopy(original, 0, resp, 0, ihl)
        for (i in 0..3) {
            resp[12 + i] = original[16 + i]  // dst <- src
            resp[16 + i] = original[12 + i]  // src <- dst
        }
        resp[2] = ((totalLen shr 8) and 0xFF).toByte()
        resp[3] = (totalLen and 0xFF).toByte()
        resp[8] = 64 // TTL
        resp[9] = protocol.toByte()
        resp[10] = 0; resp[11] = 0
        val ipCsum = ipChecksum(resp.copyOfRange(0, ihl))
        resp[10] = ((ipCsum shr 8) and 0xFF).toByte()
        resp[11] = (ipCsum and 0xFF).toByte()
    }

    // Reject TCP queries to the virtual resolver so the caller fails fast
    // instead of waiting for a response that will never arrive.
    private fun buildTcpReset(
        original: ByteArray, ihl: Int, srcPort: Int, dstPort: Int
    ): ByteArray {
        val tcpHeaderLen = 20
        val respSize = ihl + tcpHeaderLen
        val resp = ByteArray(respSize)
        swapIpHeader(original, ihl, resp, 6, respSize)

        // TCP header: swapped ports, seq = original ack, ack = original seq + payload len
        val origSeq = ((original[ihl + 4].toInt() and 0xFF).toLong() shl 24) or
            ((original[ihl + 5].toInt() and 0xFF).toLong() shl 16) or
            ((original[ihl + 6].toInt() and 0xFF).toLong() shl 8) or
            (original[ihl + 7].toInt() and 0xFF).toLong()
        val origAck = ((original[ihl + 8].toInt() and 0xFF).toLong() shl 24) or
            ((original[ihl + 9].toInt() and 0xFF).toLong() shl 16) or
            ((original[ihl + 10].toInt() and 0xFF).toLong() shl 8) or
            (original[ihl + 11].toInt() and 0xFF).toLong()
        val origDataOffset = ((original[ihl + 12].toInt() and 0xF0) shr 4) * 4
        val payloadLen = (original.size - ihl - origDataOffset).toLong().coerceAtLeast(0)

        resp[ihl] = ((dstPort shr 8) and 0xFF).toByte()
        resp[ihl + 1] = (dstPort and 0xFF).toByte()
        resp[ihl + 2] = ((srcPort shr 8) and 0xFF).toByte()
        resp[ihl + 3] = (srcPort and 0xFF).toByte()
        for (i in 0..3) resp[ihl + 4 + i] = ((origAck shr (24 - 8 * i)) and 0xFF).toByte()
        for (i in 0..3) resp[ihl + 8 + i] = (((origSeq + payloadLen) shr (24 - 8 * i)) and 0xFF).toByte()
        resp[ihl + 12] = (tcpHeaderLen / 4 shl 4).toByte() // data offset
        // RST + ACK
        resp[ihl + 13] = 0x14.toByte()
        resp[ihl + 14] = 0; resp[ihl + 15] = 0  // window
        resp[ihl + 16] = 0; resp[ihl + 17] = 0  // checksum placeholder
        resp[ihl + 18] = 0; resp[ihl + 19] = 0  // urgent pointer

        // Compute valid TCP checksum over pseudo-header + TCP header
        val respSrcIp = resp.copyOfRange(12, 16)
        val respDstIp = resp.copyOfRange(16, 20)
        val tcpHeader = resp.copyOfRange(ihl, resp.size)
        val tcpCsum = tcpChecksum(respSrcIp, respDstIp, tcpHeader)
        resp[ihl + 16] = ((tcpCsum shr 8) and 0xFF).toByte()
        resp[ihl + 17] = (tcpCsum and 0xFF).toByte()
        return resp
    }

    private fun tcpChecksum(srcIp: ByteArray, dstIp: ByteArray, tcpHeader: ByteArray): Int {
        val pseudo = ByteArray(12)
        System.arraycopy(srcIp, 0, pseudo, 0, 4)
        System.arraycopy(dstIp, 0, pseudo, 4, 4)
        pseudo[8] = 0
        pseudo[9] = 6
        pseudo[10] = ((tcpHeader.size shr 8) and 0xFF).toByte()
        pseudo[11] = (tcpHeader.size and 0xFF).toByte()
        val data = ByteArray(pseudo.size + tcpHeader.size)
        System.arraycopy(pseudo, 0, data, 0, pseudo.size)
        System.arraycopy(tcpHeader, 0, data, pseudo.size, tcpHeader.size)
        return ipChecksum(data)
    }

    // Reject non-DNS UDP queries to the virtual resolver with ICMP port unreachable.
    private fun buildIcmpPortUnreachable(original: ByteArray, ihl: Int): ByteArray {
        val embeddedLen = (ihl + 8).coerceAtMost(original.size)
        val icmpLen = 8 + embeddedLen
        val respSize = ihl + icmpLen
        val resp = ByteArray(respSize)
        swapIpHeader(original, ihl, resp, 1, respSize)

        // ICMP header: type 3 (Destination Unreachable), code 3 (Port Unreachable)
        resp[ihl] = 3
        resp[ihl + 1] = 3
        resp[ihl + 2] = 0; resp[ihl + 3] = 0  // checksum
        resp[ihl + 4] = 0; resp[ihl + 5] = 0  // unused
        resp[ihl + 6] = 0; resp[ihl + 7] = 0  // unused
        System.arraycopy(original, 0, resp, ihl + 8, embeddedLen)
        val icmpCsum = ipChecksum(resp.copyOfRange(ihl, resp.size))
        resp[ihl + 2] = ((icmpCsum shr 8) and 0xFF).toByte()
        resp[ihl + 3] = (icmpCsum and 0xFF).toByte()
        return resp
    }

    private fun forwardDnsUdp(dnsPayload: ByteArray): ByteArray? {
        val socket = DatagramSocket()
        return try {
            protect(socket)
            socket.soTimeout = 5000
            val upstream = InetAddress.getByName(VpnRoutingPolicy.UPSTREAM_DNS_ADDRESS)
            socket.send(DatagramPacket(dnsPayload, dnsPayload.size, upstream, 53))

            val responseBuffer = ByteArray(65535)
            val response = DatagramPacket(responseBuffer, responseBuffer.size)
            socket.receive(response)
            response.data.copyOf(response.length)
        } catch (e: Exception) {
            Log.e("VidiVpn", "DNS fallback failed", e)
            null
        } finally {
            socket.close()
        }
    }

    // ── DNS Forwarding ──────────────────────────────────────────────────────

    private suspend fun forwardDoH(dnsPayload: ByteArray): ByteArray? {
        val deviceStore = DeviceStore(this)
        val deviceId = deviceStore.deviceIdFlow.first() ?: return null
        val baseUrl = com.vidi.android.BuildConfig.API_BASE_URL

        val reqBody = dnsPayload.toRequestBody("application/dns-message".toMediaType())

        val request = Request.Builder()
            .url("$baseUrl/dns-query")
            .post(reqBody)
            .addHeader("X-Device-ID", deviceId)
            .addHeader("Accept", "application/dns-message")
            .build()

        return try {
            val response = ApiClient.okHttpClient.newCall(request).execute()
            val contentLength = response.body?.contentLength() ?: -1L
            if (contentLength in 1..Long.MAX_VALUE && contentLength > 65535) {
                Log.w("VidiVpn", "DoH response too large (content-length=$contentLength)")
                response.close()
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
                .setFullScreenIntent(pendingIntent, true)
                .setAutoCancel(false)
                .build()

            manager.notify(99, notification)
        }
        stopVpn()
    }

    private fun stopVpn() {
        isRunning = false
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
