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
import java.net.*
import java.nio.ByteBuffer
import java.util.concurrent.ConcurrentHashMap
import kotlin.concurrent.thread

class VidiVpnService : VpnService() {

    private var vpnInterface: ParcelFileDescriptor? = null
    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private var isRunning = false

    private val tcpConnections = ConcurrentHashMap<String, TcpProxy>()

    override fun onCreate() {
        super.onCreate()
        createNotificationChannel()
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
                .addAddress("10.0.0.2", 32)
                .addDnsServer("1.1.1.1")
                .addRoute("0.0.0.0", 0)
                .addRoute("::", 0)
                .setBlocking(false)
                .setMtu(1500)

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
            if (version != 4) return

            val ihl = (packet[0].toInt() and 0x0F) * 4
            val protocol = packet[9].toInt()
            val totalLen = ((packet[2].toInt() and 0xFF) shl 8) or (packet[3].toInt() and 0xFF)

            val srcIp = packet.copyOfRange(12, 16)
            val dstIp = packet.copyOfRange(16, 20)

            if (protocol == 17) {
                val srcPort = ((packet[ihl].toInt() and 0xFF) shl 8) or (packet[ihl + 1].toInt() and 0xFF)
                val dstPort = ((packet[ihl + 2].toInt() and 0xFF) shl 8) or (packet[ihl + 3].toInt() and 0xFF)

                if (dstPort == 53) {
                    val payloadOffset = ihl + 8
                    val dnsPayload = packet.copyOfRange(payloadOffset, packet.size)

                    val dnsMsg = Message(dnsPayload)
                    Log.d("VidiVpn", "Intercepted DNS: ${dnsMsg.question.name}")

                    val responsePayload = forwardDoH(dnsPayload)

                    if (responsePayload != null) {
                        Log.d("VidiVpn", "DoH response received, len: ${responsePayload.size}")
                        val responsePacket = buildDnsResponse(packet, ihl, srcPort, dstPort, responsePayload)
                        outputStream.write(responsePacket)
                    } else {
                        forwardUdp(packet, ihl, srcIp, dstIp, srcPort, dstPort, outputStream)
                    }
                    return
                }

                forwardUdp(packet, ihl, srcIp, dstIp, srcPort, dstPort, outputStream)
                return
            }

            if (protocol == 6) {
                val srcPort = ((packet[ihl].toInt() and 0xFF) shl 8) or (packet[ihl + 1].toInt() and 0xFF)
                val dstPort = ((packet[ihl + 2].toInt() and 0xFF) shl 8) or (packet[ihl + 3].toInt() and 0xFF)
                val tcpFlags = packet[ihl + 13].toInt() and 0xFF
                val isSyn = (tcpFlags and 0x02) != 0
                val isRst = (tcpFlags and 0x04) != 0
                val isFin = (tcpFlags and 0x01) != 0

                forwardTcp(packet, ihl, srcIp, dstIp, srcPort, dstPort, isSyn, isRst, isFin, outputStream)
                return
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

        // Copy and modify IP header
        System.arraycopy(original, 0, resp, 0, ihl)
        for (i in 0..3) {
            resp[12 + i] = original[16 + i]  // dst <- src
            resp[16 + i] = original[12 + i]  // src <- dst
        }
        resp[2] = ((respSize shr 8) and 0xFF).toByte()
        resp[3] = (respSize and 0xFF).toByte()
        resp[8] = 64 // TTL
        resp[10] = 0; resp[11] = 0
        val ipCsum = ipChecksum(resp.copyOfRange(0, ihl))
        resp[10] = ((ipCsum shr 8) and 0xFF).toByte()
        resp[11] = (ipCsum and 0xFF).toByte()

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

    // ── UDP Forwarding ──────────────────────────────────────────────────────

    private fun forwardUdp(
        packet: ByteArray, ihl: Int,
        srcIp: ByteArray, dstIp: ByteArray,
        srcPort: Int, dstPort: Int,
        outputStream: FileOutputStream
    ) {
        try {
            val payloadOffset = ihl + 8
            val payload = packet.copyOfRange(payloadOffset, packet.size)

            val socket = DatagramSocket()
            val addr = InetAddress.getByAddress(dstIp)
            val dp = DatagramPacket(payload, payload.size, addr, dstPort)
            socket.send(dp)
            socket.soTimeout = 5000

            val recvBuf = ByteArray(65535)
            val recvPacket = DatagramPacket(recvBuf, recvBuf.size)
            socket.receive(recvPacket)
            socket.close()

            val udpPayload = recvPacket.data.copyOf(recvPacket.length)
            val resp = buildIpPacket(ihl, 17, dstIp, srcIp, dstPort, srcPort, udpPayload)
            outputStream.write(resp)
        } catch (e: Exception) {
            Log.d("VidiVpn", "UDP forward failed", e)
        }
    }

    // ── TCP Forwarding ──────────────────────────────────────────────────────

    private fun forwardTcp(
        packet: ByteArray, ihl: Int,
        srcIp: ByteArray, dstIp: ByteArray,
        srcPort: Int, dstPort: Int,
        isSyn: Boolean, isRst: Boolean, isFin: Boolean,
        outputStream: FileOutputStream
    ) {
        val key = "${bytesToHex(srcIp)}:$srcPort->${bytesToHex(dstIp)}:$dstPort"

        try {
            if (isSyn && !tcpConnections.containsKey(key)) {
                val addr = InetAddress.getByAddress(dstIp)
                val socket = Socket()
                socket.connect(InetSocketAddress(addr, dstPort), 5000)

                val proxy = TcpProxy(socket, outputStream, srcIp, dstIp, srcPort, dstPort, ihl)
                tcpConnections[key] = proxy

                thread(name = "tcp-read-$key") {
                    proxy.readLoop()
                }
            }

            val proxy = tcpConnections[key] ?: return
            if (isRst || isFin) {
                tcpConnections.remove(key)
                proxy.close()
                return
            }

            val tcpHeaderLen = ((packet[ihl + 12].toInt() and 0xF0) shr 4) * 4
            val payloadOffset = ihl + tcpHeaderLen
            if (payloadOffset < packet.size) {
                val data = packet.copyOfRange(payloadOffset, packet.size)
                proxy.write(data)
            }
        } catch (e: Exception) {
            Log.d("VidiVpn", "TCP forward failed for $key", e)
        }
    }

    private inner class TcpProxy(
        private val socket: Socket,
        private val outputStream: FileOutputStream,
        private val srcIp: ByteArray,
        private val dstIp: ByteArray,
        private val srcPort: Int,
        private val dstPort: Int,
        private val ihl: Int
    ) {
        private val input = socket.getInputStream()

        fun write(data: ByteArray) {
            try {
                socket.getOutputStream().write(data)
            } catch (e: Exception) {
                Log.d("VidiVpn", "TCP write error", e)
            }
        }

        fun readLoop() {
            val buf = ByteArray(16384)
            try {
                while (isRunning && socket.isConnected && !socket.isClosed) {
                    val len = input.read(buf)
                    if (len < 0) break
                    val data = buf.copyOf(len)
                    val resp = buildIpPacket(ihl, 6, dstIp, srcIp, dstPort, srcPort, data)
                    synchronized(outputStream) {
                        outputStream.write(resp)
                    }
                }
            } catch (e: Exception) {
                Log.d("VidiVpn", "TCP read loop ended", e)
            } finally {
                close()
            }
        }

        fun close() {
            try { socket.close() } catch (_: Exception) {}
        }
    }

    // ── IP Packet Builder ──────────────────────────────────────────────────

    private fun buildIpPacket(
        ihl: Int, protocol: Int,
        srcIp: ByteArray, dstIp: ByteArray,
        srcPort: Int, dstPort: Int,
        payload: ByteArray
    ): ByteArray {
        val headerLen = ihl + (if (protocol == 17 || protocol == 6) 8 else 0)
        val packet = ByteArray(headerLen + payload.size)

        // IP header
        packet[0] = (0x45).toByte()
        val totalLen = packet.size
        packet[2] = ((totalLen shr 8) and 0xFF).toByte()
        packet[3] = (totalLen and 0xFF).toByte()
        packet[4] = ((System.nanoTime() and 0xFFFF0000) shr 16).toByte()
        packet[5] = ((System.nanoTime()) and 0xFF).toByte()
        packet[6] = 0x40.toByte()
        packet[8] = 64
        packet[9] = protocol.toByte()
        packet[10] = 0; packet[11] = 0
        System.arraycopy(srcIp, 0, packet, 12, 4)
        System.arraycopy(dstIp, 0, packet, 16, 4)
        val ipCsum = ipChecksum(packet.copyOfRange(0, ihl))
        packet[10] = ((ipCsum shr 8) and 0xFF).toByte()
        packet[11] = (ipCsum and 0xFF).toByte()

        if (protocol == 17 || protocol == 6) {
            val u = ihl
            packet[u] = ((srcPort shr 8) and 0xFF).toByte()
            packet[u + 1] = (srcPort and 0xFF).toByte()
            packet[u + 2] = ((dstPort shr 8) and 0xFF).toByte()
            packet[u + 3] = (dstPort and 0xFF).toByte()
            val segLen = 8 + payload.size
            packet[u + 4] = ((segLen shr 8) and 0xFF).toByte()
            packet[u + 5] = (segLen and 0xFF).toByte()
            packet[u + 6] = 0; packet[u + 7] = 0
        }

        System.arraycopy(payload, 0, packet, headerLen, payload.size)
        return packet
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
            if (response.isSuccessful) {
                response.body?.bytes()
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
        val deviceStore = DeviceStore(this)
        // If dev mode is active the VPN was intentionally handed off to Tailscale.
        // Skip the lock screen in that case.
        val isDevMode = runBlocking { deviceStore.devModeFlow.first() }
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
        tcpConnections.values.forEach { it.close() }
        tcpConnections.clear()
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

    private fun bytesToHex(bytes: ByteArray): String {
        return bytes.joinToString("") { "%02x".format(it) }
    }
}
