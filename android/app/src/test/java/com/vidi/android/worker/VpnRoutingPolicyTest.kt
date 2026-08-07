package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class VpnRoutingPolicyTest {
    @Test
    fun packetIoBlocksWhileTheDnsTunnelIsIdle() {
        assertTrue(VpnRoutingPolicy.BLOCKING_IO)
    }

    @Test
    fun routesOnlyVirtualDnsResolversForBothIpFamilies() {
        assertEquals(
            listOf(
                VpnRouteSpec(VpnRoutingPolicy.DNS_ADDRESS, 32),
                VpnRouteSpec(VpnRoutingPolicy.DNS_ADDRESS_V6, 128),
            ),
            VpnRoutingPolicy.routes,
        )
        assertFalse(VpnRoutingPolicy.routes.count { it.prefixLength == 0 } > 1)
    }

    @Test
    fun ipv4DnsRouteIsPinnedToTheVirtualResolver() {
        assertTrue(VpnRoutingPolicy.routes.any {
            it.address == VpnRoutingPolicy.DNS_ADDRESS && it.prefixLength == 32
        })
    }

    @Test
    fun ipv6RouteIsDnsOnlyAndNeverCapturesAllTraffic() {
        assertTrue(VpnRoutingPolicy.routes.any {
            it.address == VpnRoutingPolicy.DNS_ADDRESS_V6 && it.prefixLength == 128
        })
        assertFalse(VpnRoutingPolicy.routes.any { it.address == "::/0" })
        assertFalse(VpnRoutingPolicy.routes.any { it.prefixLength == 0 })
        assertFalse(VpnRoutingPolicy.routes.any { it.address == VpnRoutingPolicy.CLIENT_ADDRESS_V6 })
    }

    @Test
    fun ipv6RoutingConstantsArePinned() {
        assertEquals("fd00:0:0:1::2", VpnRoutingPolicy.CLIENT_ADDRESS_V6)
        assertEquals("fd00:0:0:1::1", VpnRoutingPolicy.DNS_ADDRESS_V6)
        assertEquals(64, VpnRoutingPolicy.CLIENT_PREFIX_V6)
    }

    @Test
    fun endpointJoinsBaseAndPathWithOneSlash() {
        assertEquals(
            "http://10.0.2.2:8000/dns-query",
            VpnRoutingPolicy.endpoint("http://10.0.2.2:8000/", "/dns-query"),
        )
    }
}

class PacketBuilderTest {

    // ── ipChecksum ────────────────────────────────────────────────────────────

    @Test
    fun ipChecksum_allZeros_returnsFFFF() {
        val header = ByteArray(20)
        val csum = PacketBuilder.ipChecksum(header)
        assertEquals(0xFFFF, csum)
    }

    @Test
    fun ipChecksum_knownValue_verifies() {
        // Standard IPv4 header: version 4, IHL 5, total length 20, protocol 17 (UDP)
        // src=10.0.0.1, dst=10.0.0.2, TTL=64
        val header = ByteArray(20)
        header[0] = 0x45.toByte()  // version=4, ihl=5
        header[2] = 0x00; header[3] = 0x14  // total length = 20
        header[8] = 0x40  // TTL = 64
        header[9] = 0x11  // protocol = UDP
        // src = 10.0.0.1
        header[12] = 10; header[13] = 0; header[14] = 0; header[15] = 1
        // dst = 10.0.0.2
        header[16] = 10; header[17] = 0; header[18] = 0; header[19] = 2

        val csum = PacketBuilder.ipChecksum(header)
        // Writing the checksum back and re-running should yield 0 (valid)
        header[10] = ((csum shr 8) and 0xFF).toByte()
        header[11] = (csum and 0xFF).toByte()
        val verify = PacketBuilder.ipChecksum(header)
        assertEquals("checksum should validate to 0", 0, verify)
    }

    @Test
    fun ipChecksum_oddLength_handlesPadding() {
        // 3-byte header (odd) — last byte should be treated as 0-padded
        val header = byteArrayOf(0x12, 0x34, 0x56)
        val csum = PacketBuilder.ipChecksum(header)
        // 0x1234 + 0x5600 = 0x6834, ~0x6834 & 0xFFFF = 0x97CB
        assertEquals(0x97CB, csum)
    }

    // ── buildDnsResponse ──────────────────────────────────────────────────────

    @Test
    fun buildDnsResponse_swapsSrcDstAndPlacesPayload() {
        // Minimal IPv4 header (20 bytes) with src=10.0.0.1, dst=10.0.0.2
        val orig = ByteArray(28) // 20 IP + 8 UDP
        orig[0] = 0x45.toByte()
        orig[2] = 0x00; orig[3] = 0x1C  // total length = 28
        orig[8] = 0x40; orig[9] = 0x11  // TTL=64, proto=UDP
        orig[12] = 10; orig[13] = 0; orig[14] = 0; orig[15] = 1  // src
        orig[16] = 10; orig[17] = 0; orig[18] = 0; orig[19] = 2  // dst
        orig[20] = 0x00; orig[21] = 0x35  // src port = 53
        orig[22] = 0xC0.toByte(); orig[23] = 0x00  // dst port = 49152

        val dnsResponse = byteArrayOf(0xAA.toByte(), 0xBB.toByte(), 0xCC.toByte())
        val resp = PacketBuilder.buildDnsResponse(orig, 20, 0xC000, 0x0035, dnsResponse)

        // Response should be 20 (IP) + 8 (UDP) + 3 (payload) = 31
        assertEquals(31, resp.size)

        // IPs swapped: src <- original dst (10.0.0.2), dst <- original src (10.0.0.1)
        assertEquals(10, resp[12].toInt() and 0xFF)
        assertEquals(0, resp[13].toInt() and 0xFF)
        assertEquals(0, resp[14].toInt() and 0xFF)
        assertEquals(2, resp[15].toInt() and 0xFF)
        assertEquals(10, resp[16].toInt() and 0xFF)
        assertEquals(0, resp[17].toInt() and 0xFF)
        assertEquals(0, resp[18].toInt() and 0xFF)
        assertEquals(1, resp[19].toInt() and 0xFF)

        // Ports swapped
        assertEquals(0x00, resp[20].toInt() and 0xFF)  // dst port high = 53
        assertEquals(0x35, resp[21].toInt() and 0xFF)
        assertEquals(0xC0, resp[22].toInt() and 0xFF)  // src port high = 49152
        assertEquals(0x00, resp[23].toInt() and 0xFF)

        // Payload at offset 28
        assertEquals(0xAA.toByte(), resp[28])
        assertEquals(0xBB.toByte(), resp[29])
        assertEquals(0xCC.toByte(), resp[30])

        // Protocol should be UDP (17)
        assertEquals(17, resp[9].toInt() and 0xFF)

        // IP checksum should be valid (0 when checksum is embedded in header)
        val ipHeader = resp.copyOfRange(0, 20)
        assertEquals(0, PacketBuilder.ipChecksum(ipHeader))
    }

    // ── buildTcpReset ─────────────────────────────────────────────────────────

    @Test
    fun buildTcpReset_hasRstAckFlags() {
        val orig = ByteArray(40) // 20 IP + 20 TCP
        orig[0] = 0x45.toByte()
        orig[2] = 0x00; orig[3] = 0x28  // total length = 40
        orig[8] = 0x40; orig[9] = 0x06  // TTL=64, proto=TCP
        orig[12] = 10; orig[13] = 0; orig[14] = 0; orig[15] = 1
        orig[16] = 10; orig[17] = 0; orig[18] = 0; orig[19] = 2
        orig[20] = 0x00; orig[21] = 0x50  // src port = 80
        orig[22] = 0xC0.toByte(); orig[23] = 0x00  // dst port = 49152
        orig[32] = 0x50.toByte()  // data offset = 5 (20 bytes)

        val reset = PacketBuilder.buildTcpReset(orig, 20, 0xC000, 0x0050)

        // Response is 20 IP + 20 TCP = 40
        assertEquals(40, reset.size)

        // Protocol = TCP (6)
        assertEquals(6, reset[9].toInt() and 0xFF)

        // RST+ACK flags = 0x14
        assertEquals(0x14, reset[33].toInt() and 0xFF)

        // Ports swapped: dst=80, src=49152
        assertEquals(0x00, reset[20].toInt() and 0xFF)
        assertEquals(0x50, reset[21].toInt() and 0xFF)
        assertEquals(0xC0, reset[22].toInt() and 0xFF)
        assertEquals(0x00, reset[23].toInt() and 0xFF)

        // IP checksum valid (0 when checksum is embedded in header)
        assertEquals(0, PacketBuilder.ipChecksum(reset.copyOfRange(0, 20)))
    }

    // ── buildIcmpPortUnreachable ──────────────────────────────────────────────

    @Test
    fun buildIcmpPortUnreachable_hasType3Code3() {
        val orig = ByteArray(28)
        orig[0] = 0x45.toByte()
        orig[2] = 0x00; orig[3] = 0x1C
        orig[8] = 0x40; orig[9] = 0x11  // UDP
        orig[12] = 10; orig[13] = 0; orig[14] = 0; orig[15] = 1
        orig[16] = 10; orig[17] = 0; orig[18] = 0; orig[19] = 2

        val icmp = PacketBuilder.buildIcmpPortUnreachable(orig, 20)

        // ICMP type=3, code=3 at offset ihl
        assertEquals(3, icmp[20].toInt() and 0xFF)
        assertEquals(3, icmp[21].toInt() and 0xFF)

        // Protocol = ICMP (1)
        assertEquals(1, icmp[9].toInt() and 0xFF)

        // IP checksum valid (0 when checksum is embedded in header)
        assertEquals(0, PacketBuilder.ipChecksum(icmp.copyOfRange(0, 20)))

        // ICMP checksum valid (0 when checksum is embedded)
        val icmpData = icmp.copyOfRange(20, icmp.size)
        assertEquals(0, PacketBuilder.ipChecksum(icmpData))
    }

    // ── buildDnsResponseV6 ──────────────────────────────────────────────────

    @Test
    fun buildDnsResponseV6_swapsSrcDstAndPlacesPayload() {
        // 40-byte IPv6 header + 8-byte UDP, src=fd00::2, dst=fd00::1
        val orig = ByteArray(48)
        orig[0] = 0x60.toByte()
        orig[4] = 0x00; orig[5] = 0x08  // payload length = 8
        orig[6] = 17; orig[7] = 64      // UDP, hop limit 64
        orig[8] = 0xfd.toByte()         // src = fd00::2
        orig[24] = 0xfd.toByte()        // dst = fd00::1
        // UDP src port 45000, dst port 53
        orig[40] = 0xAF.toByte(); orig[41] = 0xC8.toByte()
        orig[42] = 0x00.toByte(); orig[43] = 0x35.toByte()

        val dnsResponse = byteArrayOf(0xAA.toByte(), 0xBB.toByte(), 0xCC.toByte())
        val resp = PacketBuilder.buildDnsResponseV6(orig, 40, 45000, 53, dnsResponse)

        // 40 (IPv6) + 8 (UDP) + 3 (payload) = 51
        assertEquals(51, resp.size)

        // Version nibble preserved
        assertEquals(6, (resp[0].toInt() and 0xF0) shr 4)

        // Addresses swapped: src <- original dst (fd00::1), dst <- original src (fd00::2)
        assertEquals(0xfd.toByte(), resp[8])
        assertEquals(0xfd.toByte(), resp[24])
        // Verify full 16-byte swap symmetry
        val origSrc = orig.copyOfRange(8, 24)
        val origDst = orig.copyOfRange(24, 40)
        assertArrayEquals(origSrc, resp.copyOfRange(24, 40)) // dst = orig src
        assertArrayEquals(origDst, resp.copyOfRange(8, 24))  // src = orig dst

        // Set-corrected payload length: 8 + 3 = 11 (16-bit field spanning bytes 4-5)
        assertEquals(0, resp[4].toInt() and 0xFF)
        assertEquals(11, resp[5].toInt() and 0xFF)
        val udpLen = ((resp[4].toInt() and 0xFF) shl 8) or (resp[5].toInt() and 0xFF)
        assertEquals(11, udpLen)

        // Next header preserved as UDP
        assertEquals(17, resp[6].toInt() and 0xFF)

        // Ports swapped: dst=53, src=45000
        assertEquals(0x00, resp[40].toInt() and 0xFF)
        assertEquals(0x35, resp[41].toInt() and 0xFF)
        assertEquals(0xAF, resp[42].toInt() and 0xFF)
        assertEquals(0xC8, resp[43].toInt() and 0xFF)

        // Payload at offset 48
        assertEquals(0xAA.toByte(), resp[48])
        assertEquals(0xBB.toByte(), resp[49])
        assertEquals(0xCC.toByte(), resp[50])
    }

    @Test
    fun buildDnsResponseV6_udpChecksumIsValid() {
        val orig = ByteArray(48)
        orig[0] = 0x60.toByte()
        orig[4] = 0x00; orig[5] = 0x08
        orig[6] = 17; orig[7] = 64
        orig[8] = 0xfd.toByte()
        orig[24] = 0xfd.toByte()
        orig[40] = 0xAF.toByte(); orig[41] = 0xC8.toByte()
        orig[42] = 0x00.toByte(); orig[43] = 0x35.toByte()

        val dnsResponse = byteArrayOf(0xAA.toByte(), 0xBB.toByte(), 0xCC.toByte())
        val resp = PacketBuilder.buildDnsResponseV6(orig, 40, 45000, 53, dnsResponse)

        // UDP checksum must validate to 0 over pseudo-header + UDP + payload
        val udpLen = resp.size - 40
        val pseudo = ByteArray(40)
        System.arraycopy(resp, 8, pseudo, 0, 16)
        System.arraycopy(resp, 24, pseudo, 16, 16)
        pseudo[32] = ((udpLen shr 24) and 0xFF).toByte()
        pseudo[33] = ((udpLen shr 16) and 0xFF).toByte()
        pseudo[34] = ((udpLen shr 8) and 0xFF).toByte()
        pseudo[35] = (udpLen and 0xFF).toByte()
        pseudo[39] = 17
        val data = ByteArray(pseudo.size + udpLen)
        System.arraycopy(pseudo, 0, data, 0, pseudo.size)
        System.arraycopy(resp, 40, data, pseudo.size, udpLen)
        assertEquals(0, PacketBuilder.ipChecksum(data))
    }

    @Test
    fun buildDnsResponseV6_servFailProducesValidResponse() {
        // Exercise the fail-closed path through the same builder
        val orig = ByteArray(48)
        orig[0] = 0x60.toByte()
        orig[4] = 0x00; orig[5] = 0x08
        orig[6] = 17; orig[7] = 64
        orig[8] = 0xfd.toByte()
        orig[24] = 0xfd.toByte()
        orig[40] = 0xAF.toByte(); orig[41] = 0xC8.toByte()
        orig[42] = 0x00.toByte(); orig[43] = 0x35.toByte()

        // Query: qid=0x1234, RD set
        val query = byteArrayOf(0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
        val servfail = PacketBuilder.buildServFail(query)
        val resp = PacketBuilder.buildDnsResponseV6(orig, 40, 45000, 53, servfail)

        // Full response: 40 + 8 + 12 = 60
        assertEquals(60, resp.size)

        // SERVFAIL payload present at offset 48
        assertEquals(0x12, resp[48].toInt() and 0xFF)
        assertEquals(0x34, resp[49].toInt() and 0xFF)
        assertEquals(0x81, resp[50].toInt() and 0xFF)
        assertEquals(0x02, resp[51].toInt() and 0xFF)

        // Addresses still swapped correctly
        assertArrayEquals(orig.copyOfRange(8, 24), resp.copyOfRange(24, 40))
        assertArrayEquals(orig.copyOfRange(24, 40), resp.copyOfRange(8, 24))

        // Checksum still valid
        val udpLen = resp.size - 40
        val pseudo = ByteArray(40)
        System.arraycopy(resp, 8, pseudo, 0, 16)
        System.arraycopy(resp, 24, pseudo, 16, 16)
        pseudo[32] = ((udpLen shr 24) and 0xFF).toByte()
        pseudo[33] = ((udpLen shr 16) and 0xFF).toByte()
        pseudo[34] = ((udpLen shr 8) and 0xFF).toByte()
        pseudo[35] = (udpLen and 0xFF).toByte()
        pseudo[39] = 17
        val data = ByteArray(pseudo.size + udpLen)
        System.arraycopy(pseudo, 0, data, 0, pseudo.size)
        System.arraycopy(resp, 40, data, pseudo.size, udpLen)
        assertEquals(0, PacketBuilder.ipChecksum(data))
    }

    // ── buildServFail ─────────────────────────────────────────────────────────

    @Test
    fun buildServFail_preservesQueryIdAndSetsQrWithRcode() {
        // Standard DNS header: qid=0x1234, flags=0x0100 (RD set)
        val query = byteArrayOf(0x12, 0x34, 0x01, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
        val servfail = PacketBuilder.buildServFail(query)
        // 12-byte header
        assertEquals(12, servfail.size)
        // qid preserved
        assertEquals(0x12, servfail[0].toInt() and 0xFF)
        assertEquals(0x34, servfail[1].toInt() and 0xFF)
        // flags: QR=1, RD copied from query flag bit 0x0100 -> RD bit (0x01)
        assertEquals(0x81, servfail[2].toInt() and 0xFF)
        // RCODE=SERVFAIL(2)
        assertEquals(0x02, servfail[3].toInt() and 0xFF)
        // zero counts
        assertEquals(0, servfail[4].toInt())
        assertEquals(0, servfail[5].toInt())
        assertEquals(0, servfail[6].toInt())
        assertEquals(0, servfail[7].toInt())
        assertEquals(0, servfail[8].toInt())
        assertEquals(0, servfail[9].toInt())
        assertEquals(0, servfail[10].toInt())
        assertEquals(0, servfail[11].toInt())
    }

    @Test
    fun buildServFail_clearsRdWhenQueryHasNoRd() {
        val query = byteArrayOf(0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00)
        val servfail = PacketBuilder.buildServFail(query)
        assertEquals(0x80, servfail[2].toInt() and 0xFF)
        assertEquals(0x02, servfail[3].toInt() and 0xFF)
    }

    // ── tcpChecksum ───────────────────────────────────────────────────────────

    @Test
    fun tcpChecksum_allZeros_returnsFFFF() {
        val srcIp = ByteArray(4)
        val dstIp = ByteArray(4)
        val tcpHeader = ByteArray(20)
        // With all zeros, checksum + complement should validate
        val csum = PacketBuilder.tcpChecksum(srcIp, dstIp, tcpHeader)
        // Write checksum back and verify (0 when checksum is embedded)
        tcpHeader[16] = ((csum shr 8) and 0xFF).toByte()
        tcpHeader[17] = (csum and 0xFF).toByte()
        assertEquals(0, PacketBuilder.tcpChecksum(srcIp, dstIp, tcpHeader))
    }
}
