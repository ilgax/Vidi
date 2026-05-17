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
import kotlinx.coroutines.*
import kotlinx.coroutines.flow.first
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import org.xbill.DNS.Message
import java.io.FileInputStream
import java.io.FileOutputStream
import java.net.InetSocketAddress
import java.nio.ByteBuffer

class VidiVpnService : VpnService() {

    private var vpnInterface: ParcelFileDescriptor? = null
    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())
    private var isRunning = false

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
                .addDnsServer("10.0.0.2")
                .addRoute("0.0.0.0", 0) // Route all, but we will filter
                .addRoute("::", 0)
                .setBlocking(false)
            
            // CRITICAL: Prevent the app from catching its own traffic
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.LOLLIPOP) {
                builder.addDisallowedApplication(packageName)
            }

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
            if (version != 4) return // Only handle IPv4 for now

            val ihl = (packet[0].toInt() and 0x0F) * 4
            val protocol = packet[9].toInt()
            
            if (protocol != 17) return // Only handle UDP

            val srcPort = ((packet[ihl].toInt() and 0xFF) shl 8) or (packet[ihl + 1].toInt() and 0xFF)
            val dstPort = ((packet[ihl + 2].toInt() and 0xFF) shl 8) or (packet[ihl + 3].toInt() and 0xFF)

            if (dstPort == 53) {
                val udpHeaderLen = 8
                val payloadOffset = ihl + udpHeaderLen
                val dnsPayload = packet.copyOfRange(payloadOffset, packet.size)

                // 1. Parse with dnsjava to verify it's valid
                val dnsMsg = Message(dnsPayload)
                Log.d("VidiVpn", "Intercepted DNS: ${dnsMsg.question.name}")

                // 2. Forward via DoH
                val responsePayload = forwardDoH(dnsPayload)

                if (responsePayload != null) {
                    Log.d("VidiVpn", "DoH response received, len: ${responsePayload.size}")
                }
            }
        } catch (e: Exception) {
            Log.e("VidiVpn", "Error parsing packet", e)
        }
    }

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
        // If the OS or user kills the VPN, instantly lock the device
        val intent = Intent(this, LockActivity::class.java).apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP)
            putExtra("until", "indefinite")
            putExtra("message", getString(R.string.vpn_revoke_message))
        }
        startActivity(intent)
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
