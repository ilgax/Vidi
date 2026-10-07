package com.vidi.android.worker

import android.util.Log
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.Response
import okhttp3.WebSocket
import okhttp3.WebSocketListener
import okio.ByteString
import okio.ByteString.Companion.toByteString
import java.io.BufferedInputStream
import java.io.ByteArrayOutputStream
import java.io.IOException
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.ServerSocket
import java.net.Socket
import java.net.URI
import java.util.Locale
import java.util.concurrent.CountDownLatch
import java.util.concurrent.ExecutorService
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicBoolean

/** A request the local proxy accepted, reduced to where it goes and what to send first. */
internal data class ProxyRequest(
    val host: String,
    val port: Int,
    val isConnect: Boolean,
    /** Plain-HTTP request head rewritten to origin form; null for CONNECT. */
    val forwardHead: ByteArray?,
)

/**
 * Parses what apps send to the system HTTP proxy: `CONNECT host:port` for
 * HTTPS, or an absolute-URI request for plain HTTP.
 */
internal object ProxyRequestParser {
    const val MAX_HEAD_BYTES = 16 * 1024

    private val hopByHopHeaders = setOf("proxy-connection", "proxy-authorization", "connection", "keep-alive")

    fun parse(head: String): ProxyRequest? {
        val lines = head.split("\r\n")
        val parts = lines.firstOrNull()?.split(' ') ?: return null
        if (parts.size != 3 || !parts[2].startsWith("HTTP/1.")) return null
        val method = parts[0].uppercase(Locale.ROOT)
        val target = parts[1]
        if (method == "CONNECT") {
            val (host, port) = splitAuthority(target, defaultPort = null) ?: return null
            return ProxyRequest(host, port, isConnect = true, forwardHead = null)
        }
        val uri = runCatching { URI(target) }.getOrNull() ?: return null
        if (!uri.scheme.equals("http", ignoreCase = true) || uri.rawAuthority.isNullOrEmpty()) return null
        val (host, port) = splitAuthority(uri.rawAuthority, defaultPort = 80) ?: return null
        val path = buildString {
            append(uri.rawPath?.takeIf { it.isNotEmpty() } ?: "/")
            uri.rawQuery?.let { append('?').append(it) }
        }
        val rewritten = StringBuilder("$method $path ${parts[2]}\r\n")
        // One request per tunnel: a kept-alive connection could otherwise
        // carry a second request to a different host past the policy check.
        lines.drop(1).filter { it.isNotEmpty() }.forEach { line ->
            val name = line.substringBefore(':').trim().lowercase(Locale.ROOT)
            if (name !in hopByHopHeaders) rewritten.append(line).append("\r\n")
        }
        rewritten.append("Connection: close\r\n\r\n")
        return ProxyRequest(host, port, isConnect = false, forwardHead = rewritten.toString().toByteArray(Charsets.ISO_8859_1))
    }

    private fun splitAuthority(authority: String, defaultPort: Int?): Pair<String, Int>? {
        val withoutUser = authority.substringAfterLast('@')
        val host: String
        val portText: String?
        if (withoutUser.startsWith("[")) {
            val end = withoutUser.indexOf(']')
            if (end < 0) return null
            host = withoutUser.substring(1, end)
            portText = withoutUser.substring(end + 1).removePrefix(":").ifEmpty { null }
        } else {
            host = withoutUser.substringBefore(':')
            portText = withoutUser.substringAfter(':', "").ifEmpty { null }
        }
        val port = portText?.toIntOrNull() ?: defaultPort ?: return null
        if (host.isBlank() || port !in 1..65535) return null
        return host.lowercase(Locale.ROOT) to port
    }

    /** Reads up to the blank line that ends the request head, or null if it never comes. */
    fun readHead(input: InputStream): String? {
        val buffer = ByteArrayOutputStream()
        var matched = 0
        val terminator = byteArrayOf('\r'.code.toByte(), '\n'.code.toByte(), '\r'.code.toByte(), '\n'.code.toByte())
        while (buffer.size() < MAX_HEAD_BYTES) {
            val next = input.read()
            if (next < 0) return null
            buffer.write(next)
            matched = if (next.toByte() == terminator[matched]) matched + 1 else if (next == '\r'.code) 1 else 0
            if (matched == terminator.size) {
                return buffer.toString(Charsets.ISO_8859_1.name()).removeSuffix("\r\n\r\n")
            }
        }
        return null
    }
}

/**
 * Local HTTP proxy for full-tunnel mode. The VPN advertises it as the system
 * proxy; each accepted connection is carried to the Vidi server's `/tunnel`
 * endpoint as one WebSocket, so the school network only ever sees HTTPS to
 * the Vidi domain. Vidi itself is excluded from the VPN, so these WebSockets
 * leave over the real network instead of looping back here.
 */
internal class FullTunnelProxy(
    private val tunnelUrl: String,
    private val deviceToken: () -> String?,
    private val client: OkHttpClient = defaultClient,
) {
    companion object {
        private const val TAG = "VidiFullTunnel"
        private const val COPY_BUFFER_BYTES = 32 * 1024
        private const val MAX_QUEUED_BYTES = 2L * 1024 * 1024
        private const val OPEN_TIMEOUT_SECONDS = 15L
        const val HOST_HEADER = "X-Vidi-Tunnel-Host"
        const val PORT_HEADER = "X-Vidi-Tunnel-Port"

        private val defaultClient: OkHttpClient by lazy {
            OkHttpClient.Builder()
                .connectTimeout(10, TimeUnit.SECONDS)
                .readTimeout(0, TimeUnit.MILLISECONDS)
                .pingInterval(30, TimeUnit.SECONDS)
                .build()
        }
    }

    private val running = AtomicBoolean(false)
    @Volatile private var serverSocket: ServerSocket? = null
    @Volatile private var executor: ExecutorService? = null

    /** Starts listening on a loopback port (once) and returns it. */
    @Synchronized
    fun start(): Int {
        serverSocket?.takeIf { !it.isClosed }?.let { return it.localPort }
        val socket = ServerSocket()
        socket.reuseAddress = true
        // Bind the exact address the VPN advertises. On Android,
        // InetAddress.getLoopbackAddress() is ::1, which never accepts the
        // apps' connections to 127.0.0.1.
        socket.bind(InetSocketAddress(InetAddress.getByName(VpnRoutingPolicy.LOCAL_PROXY_HOST), 0), 128)
        val pool = Executors.newCachedThreadPool { runnable ->
            Thread(runnable, "vidi-full-tunnel").apply { isDaemon = true }
        }
        serverSocket = socket
        executor = pool
        running.set(true)
        pool.execute { acceptLoop(socket, pool) }
        return socket.localPort
    }

    @Synchronized
    fun stop() {
        running.set(false)
        runCatching { serverSocket?.close() }
        serverSocket = null
        executor?.shutdownNow()
        executor = null
    }

    private fun acceptLoop(socket: ServerSocket, pool: ExecutorService) {
        while (running.get() && !socket.isClosed) {
            val client = try {
                socket.accept()
            } catch (_: IOException) {
                break
            }
            try {
                pool.execute { handle(client) }
            } catch (_: Exception) {
                runCatching { client.close() }
            }
        }
    }

    private fun handle(local: Socket) {
        try {
            local.tcpNoDelay = true
            local.soTimeout = 30_000
            val input = BufferedInputStream(local.getInputStream(), COPY_BUFFER_BYTES)
            val output = local.getOutputStream()
            val head = ProxyRequestParser.readHead(input)
            val request = head?.let(ProxyRequestParser::parse)
            if (request == null) {
                respond(output, 400, "Bad Request")
                local.close()
                return
            }
            local.soTimeout = 0
            val bridge = TunnelBridge(local, output)
            val opened = openTunnel(request, bridge)
            if (opened != null) {
                respond(output, opened.first, opened.second)
                local.close()
                return
            }
            if (request.isConnect) {
                synchronized(output) {
                    output.write("HTTP/1.1 200 Connection Established\r\n\r\n".toByteArray(Charsets.ISO_8859_1))
                    output.flush()
                }
            } else {
                request.forwardHead?.let { bridge.send(it, it.size) }
            }
            bridge.pumpLocalToTunnel(input)
        } catch (e: Exception) {
            runCatching { local.close() }
            runCatching { Log.d(TAG, "proxied connection ended: ${e.javaClass.simpleName}") }
        }
    }

    /** Opens the WebSocket; returns null on success or the status to give the app. */
    private fun openTunnel(request: ProxyRequest, bridge: TunnelBridge): Pair<Int, String>? {
        val token = deviceToken() ?: return 503 to "Service Unavailable"
        val httpRequest = Request.Builder()
            .url(tunnelUrl)
            .header("X-Device-ID", token)
            .header(HOST_HEADER, request.host)
            .header(PORT_HEADER, request.port.toString())
            .build()
        client.newWebSocket(httpRequest, bridge)
        if (!bridge.awaitOpen(OPEN_TIMEOUT_SECONDS)) {
            bridge.cancel()
            return 504 to "Gateway Timeout"
        }
        return when (val code = bridge.failureCode) {
            null -> null
            403 -> 403 to "Blocked by Vidi"
            429 -> 429 to "Too Many Requests"
            else -> 502 to "Bad Gateway (${code.takeIf { it > 0 } ?: "network"})"
        }
    }

    private fun respond(output: OutputStream, code: Int, reason: String) {
        runCatching {
            val body = "$reason\n"
            output.write(
                ("HTTP/1.1 $code $reason\r\nContent-Type: text/plain\r\n" +
                    "Content-Length: ${body.length}\r\nConnection: close\r\n\r\n$body")
                    .toByteArray(Charsets.ISO_8859_1),
            )
            output.flush()
        }
    }

    private inner class TunnelBridge(
        private val local: Socket,
        private val localOutput: OutputStream,
    ) : WebSocketListener() {
        private val opened = CountDownLatch(1)
        @Volatile private var webSocket: WebSocket? = null
        @Volatile var failureCode: Int? = null
            private set
        private val closed = AtomicBoolean(false)

        fun awaitOpen(seconds: Long): Boolean = opened.await(seconds, TimeUnit.SECONDS)

        fun cancel() {
            webSocket?.cancel()
        }

        fun send(bytes: ByteArray, length: Int) {
            val socket = webSocket ?: throw IOException("tunnel not open")
            // OkHttp queues sends without limit until 16 MiB, then fails the
            // socket; wait for the queue to drain instead so uploads keep pace.
            while (socket.queueSize() > MAX_QUEUED_BYTES) {
                if (closed.get()) throw IOException("tunnel closed")
                Thread.sleep(5)
            }
            if (!socket.send(bytes.toByteString(0, length))) throw IOException("tunnel closed")
        }

        fun pumpLocalToTunnel(input: InputStream) {
            val buffer = ByteArray(COPY_BUFFER_BYTES)
            try {
                while (!closed.get()) {
                    val read = input.read(buffer)
                    if (read < 0) break
                    if (read > 0) send(buffer, read)
                }
                webSocket?.close(1000, null)
            } catch (_: IOException) {
                webSocket?.cancel()
                finish()
            }
        }

        override fun onOpen(webSocket: WebSocket, response: Response) {
            this.webSocket = webSocket
            opened.countDown()
        }

        override fun onMessage(webSocket: WebSocket, bytes: ByteString) {
            try {
                // Runs on OkHttp's reader thread: a slow app naturally pauses
                // reading from the server.
                synchronized(localOutput) {
                    bytes.write(localOutput)
                    localOutput.flush()
                }
            } catch (_: IOException) {
                webSocket.cancel()
                finish()
            }
        }

        override fun onClosing(webSocket: WebSocket, code: Int, reason: String) {
            webSocket.close(1000, null)
            finish()
        }

        override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
            finish()
        }

        override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
            if (opened.count > 0) {
                failureCode = response?.code ?: 0
                response?.close()
                opened.countDown()
                return
            }
            finish()
        }

        private fun finish() {
            if (closed.compareAndSet(false, true)) {
                runCatching { local.close() }
            }
        }
    }
}
