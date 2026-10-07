package com.vidi.android.worker

import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.DataInputStream
import java.io.InputStream
import java.io.OutputStream
import java.net.InetAddress
import java.net.ServerSocket
import java.net.Socket
import java.security.MessageDigest
import java.util.Base64
import java.util.concurrent.ConcurrentHashMap
import kotlin.concurrent.thread

class FullTunnelProxyTest {
    @Test
    fun `parses CONNECT targets`() {
        val request = ProxyRequestParser.parse("CONNECT www.YouTube.com:443 HTTP/1.1\r\nHost: www.youtube.com:443")!!
        assertEquals("www.youtube.com", request.host)
        assertEquals(443, request.port)
        assertTrue(request.isConnect)
        assertNull(request.forwardHead)

        val v6 = ProxyRequestParser.parse("CONNECT [2606:4700::1111]:443 HTTP/1.1")!!
        assertEquals("2606:4700::1111", v6.host)
    }

    @Test
    fun `rewrites plain HTTP to origin form with one request per tunnel`() {
        val request = ProxyRequestParser.parse(
            "GET http://example.com/watch?v=1 HTTP/1.1\r\nHost: example.com\r\n" +
                "Proxy-Connection: keep-alive\r\nConnection: keep-alive\r\nAccept: */*",
        )!!
        assertEquals("example.com", request.host)
        assertEquals(80, request.port)
        assertFalse(request.isConnect)
        assertEquals(
            "GET /watch?v=1 HTTP/1.1\r\nHost: example.com\r\nAccept: */*\r\nConnection: close\r\n\r\n",
            String(request.forwardHead!!, Charsets.ISO_8859_1),
        )
    }

    @Test
    fun `rejects requests that are not proxy requests`() {
        assertNull(ProxyRequestParser.parse("GET /relative HTTP/1.1"))
        assertNull(ProxyRequestParser.parse("CONNECT example.com HTTP/1.1"))
        assertNull(ProxyRequestParser.parse("CONNECT example.com:99999 HTTP/1.1"))
        assertNull(ProxyRequestParser.parse("GET ftp://example.com/ HTTP/1.1"))
        assertNull(ProxyRequestParser.parse("garbage"))
    }

    @Test
    fun `reads the request head and leaves the body unread`() {
        val input = ByteArrayInputStream("CONNECT a.com:443 HTTP/1.1\r\nHost: a\r\n\r\nBODY".toByteArray())
        assertEquals("CONNECT a.com:443 HTTP/1.1\r\nHost: a", ProxyRequestParser.readHead(input))
        assertEquals("BODY", String(input.readBytes()))
        assertNull(ProxyRequestParser.readHead(ByteArrayInputStream("CONNECT a.com:443 HTTP/1.1\r\n".toByteArray())))
    }

    @Test
    fun `relays bytes between the app and the tunnel`() {
        FakeTunnelServer().use { server ->
            val proxy = FullTunnelProxy("http://127.0.0.1:${server.port}/tunnel", { "token" })
            val port = proxy.start()
            try {
                Socket(VpnRoutingPolicy.LOCAL_PROXY_HOST, port).use { app ->
                    app.soTimeout = 5_000
                    app.getOutputStream().write("CONNECT www.youtube.com:443 HTTP/1.1\r\nHost: x\r\n\r\n".toByteArray())
                    val input = app.getInputStream()
                    assertEquals("HTTP/1.1 200 Connection Established", ProxyRequestParser.readHead(input))
                    app.getOutputStream().write("hello".toByteArray())
                    val echoed = ByteArray(5)
                    DataInputStream(input).readFully(echoed)
                    assertArrayEquals("HELLO".toByteArray(), echoed)
                }
                assertEquals("token", server.headers["x-device-id"])
                assertEquals("www.youtube.com", server.headers["x-vidi-tunnel-host"])
                assertEquals("443", server.headers["x-vidi-tunnel-port"])
            } finally {
                proxy.stop()
            }
        }
    }

    @Test
    fun `listens on the IPv4 loopback address the VPN advertises`() {
        val proxy = FullTunnelProxy("http://127.0.0.1:1/tunnel", { "token" })
        val port = proxy.start()
        try {
            // Android's getLoopbackAddress() is ::1; apps are told 127.0.0.1.
            Socket(java.net.Inet4Address.getByName("127.0.0.1"), port).close()
        } finally {
            proxy.stop()
        }
    }

    @Test
    fun `reports a blocked site to the app`() {
        FakeTunnelServer(rejectWith = 403).use { server ->
            val proxy = FullTunnelProxy("http://127.0.0.1:${server.port}/tunnel", { "token" })
            val port = proxy.start()
            try {
                Socket(VpnRoutingPolicy.LOCAL_PROXY_HOST, port).use { app ->
                    app.soTimeout = 5_000
                    app.getOutputStream().write("CONNECT blocked.example:443 HTTP/1.1\r\n\r\n".toByteArray())
                    val head = ProxyRequestParser.readHead(app.getInputStream())!!
                    assertTrue(head, head.startsWith("HTTP/1.1 403 "))
                }
            } finally {
                proxy.stop()
            }
        }
    }

    /** Minimal WebSocket server: accepts one upgrade and echoes frames upper-cased. */
    private class FakeTunnelServer(private val rejectWith: Int? = null) : AutoCloseable {
        private val socket = ServerSocket(0, 8, InetAddress.getLoopbackAddress())
        val port: Int get() = socket.localPort
        val headers = ConcurrentHashMap<String, String>()

        init {
            thread(isDaemon = true) {
                runCatching {
                    socket.accept().use { client -> serve(client.getInputStream(), client.getOutputStream()) }
                }
            }
        }

        private fun serve(input: InputStream, output: OutputStream) {
            val head = ProxyRequestParser.readHead(input) ?: return
            head.split("\r\n").drop(1).forEach { line ->
                headers[line.substringBefore(':').trim().lowercase()] = line.substringAfter(':').trim()
            }
            if (rejectWith != null) {
                output.write("HTTP/1.1 $rejectWith Nope\r\nContent-Length: 0\r\nConnection: close\r\n\r\n".toByteArray())
                output.flush()
                return
            }
            val accept = Base64.getEncoder().encodeToString(
                MessageDigest.getInstance("SHA-1").digest(
                    (headers["sec-websocket-key"] + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11").toByteArray(),
                ),
            )
            output.write(
                ("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
                    "Sec-WebSocket-Accept: $accept\r\n\r\n").toByteArray(),
            )
            output.flush()
            val data = DataInputStream(input)
            while (true) {
                val first = data.read()
                if (first < 0) return
                val second = data.read()
                var length = (second and 0x7f).toLong()
                if (length == 126L) length = data.readUnsignedShort().toLong()
                if (length == 127L) length = data.readLong()
                val mask = ByteArray(4).also(data::readFully)
                val payload = ByteArray(length.toInt()).also(data::readFully)
                for (i in payload.indices) payload[i] = (payload[i].toInt() xor mask[i % 4].toInt()).toByte()
                when (first and 0x0f) {
                    0x2 -> {
                        val reply = String(payload).uppercase().toByteArray()
                        output.write(byteArrayOf(0x82.toByte(), reply.size.toByte()))
                        output.write(reply)
                        output.flush()
                    }
                    0x8 -> {
                        output.write(byteArrayOf(0x88.toByte(), 0))
                        output.flush()
                        return
                    }
                }
            }
        }

        override fun close() {
            socket.close()
        }
    }
}
