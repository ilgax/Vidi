package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertFalse
import org.junit.Test

class DnsPacketClassifierTest {

    private fun ipv4Packet(
        protocol: Int,
        srcPort: Int,
        dstPort: Int,
        payloadSize: Int,
        ihl: Int = 20,
    ): ByteArray {
        val total = ihl + 8 + payloadSize
        val pkt = ByteArray(total)
        pkt[0] = 0x45.toByte()
        pkt[2] = ((total shr 8) and 0xFF).toByte()
        pkt[3] = (total and 0xFF).toByte()
        pkt[9] = protocol.toByte()
        pkt[10] = if (protocol == 17) 0 else 0
        // src 10.0.0.1, dst 10.0.0.2
        pkt[12] = 10; pkt[13] = 0; pkt[14] = 0; pkt[15] = 1
        pkt[16] = 10; pkt[17] = 0; pkt[18] = 0; pkt[19] = 2
        pkt[ihl] = ((srcPort shr 8) and 0xFF).toByte()
        pkt[ihl + 1] = (srcPort and 0xFF).toByte()
        pkt[ihl + 2] = ((dstPort shr 8) and 0xFF).toByte()
        pkt[ihl + 3] = (dstPort and 0xFF).toByte()
        return pkt
    }

    private fun ipv6Packet(
        nextHeader: Int,
        srcPort: Int,
        dstPort: Int,
        payloadSize: Int = 8,
    ): ByteArray {
        val total = 40 + payloadSize
        val pkt = ByteArray(total)
        pkt[0] = 0x60.toByte()
        pkt[4] = ((total shr 8) and 0xFF).toByte()
        pkt[5] = (total and 0xFF).toByte()
        pkt[6] = nextHeader.toByte()
        pkt[7] = 64
        // src fd00::2, dst fd00::1
        pkt[8] = 0xfd.toByte()
        pkt[24] = 0xfd.toByte()
        pkt[40] = ((srcPort shr 8) and 0xFF).toByte()
        pkt[41] = (srcPort and 0xFF).toByte()
        pkt[42] = ((dstPort shr 8) and 0xFF).toByte()
        pkt[43] = (dstPort and 0xFF).toByte()
        return pkt
    }

    @Test
    fun udpDnsQuery_isForwardedWithFullPacket() {
        val pkt = ipv4Packet(protocol = 17, srcPort = 45000, dstPort = 53, payloadSize = 17)
        val action = DnsPacketClassifier.classify(pkt)
        assertFalse(action is DnsPacketAction.RejectTcp)
        assertFalse(action is DnsPacketAction.RejectUdp)
        assertFalse(action is DnsPacketAction.DropNonIpv4)
        assertFalse(action is DnsPacketAction.DropMalformed)
        val forward = action as DnsPacketAction.ForwardDns
        // The worker needs the full IPv4 packet to rebuild the response.
        assertEquals(pkt.size, forward.packet.size)
        assertArrayEquals(pkt, forward.packet)
    }

    @Test
    fun udpNonDns_isRejected() {
        val pkt = ipv4Packet(protocol = 17, srcPort = 45000, dstPort = 123, payloadSize = 4)
        assertEquals(DnsPacketAction.RejectUdp, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun tcpToResolver_isRejected() {
        val pkt = ipv4Packet(protocol = 6, srcPort = 45000, dstPort = 53, payloadSize = 4)
        assertEquals(DnsPacketAction.RejectTcp, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun ipv6UdpDns_isForwardedWithFullPacket() {
        val pkt = ipv6Packet(nextHeader = 17, srcPort = 45000, dstPort = 53, payloadSize = 17)
        val action = DnsPacketClassifier.classify(pkt)
        val forward = action as DnsPacketAction.ForwardDns
        // The worker needs the full IPv6 packet to rebuild the response.
        assertEquals(pkt.size, forward.packet.size)
        assertArrayEquals(pkt, forward.packet)
    }

    @Test
    fun ipv6UdpDns_hasHeaderOffsetAtByte40() {
        val pkt = ipv6Packet(nextHeader = 17, srcPort = 45000, dstPort = 53, payloadSize = 17)
        val forward = DnsPacketClassifier.classify(pkt) as DnsPacketAction.ForwardDns
        // IPv6 header is fixed 40 bytes; UDP header follows at 40, DNS at 48
        assertEquals(40, DnsPacketClassifier.IPV6_HEADER_LEN)
        assertEquals(6, (forward.packet[0].toInt() and 0xF0) shr 4)
    }

    @Test
    fun ipv6UdpNonDns_isRejectedAsUdp() {
        val pkt = ipv6Packet(nextHeader = 17, srcPort = 45000, dstPort = 123)
        assertEquals(DnsPacketAction.RejectUdp, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun ipv6Tcp_isMalformedAndNeverForwarded() {
        val pkt = ipv6Packet(nextHeader = 6, srcPort = 45000, dstPort = 443)
        assertEquals(DnsPacketAction.DropMalformed, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun ipv6UdpWithTruncatedDnsPayload_isMalformed() {
        // nextHeader UDP but only 6 bytes after the 40-byte header (needs 8)
        val pkt = ByteArray(46)
        pkt[0] = 0x60.toByte()
        pkt[6] = 17
        pkt[42] = 0x00; pkt[43] = 0x35
        assertEquals(DnsPacketAction.DropMalformed, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun truncatedIpv6_isMalformed() {
        val pkt = ByteArray(10)
        pkt[0] = 0x60.toByte()
        assertEquals(DnsPacketAction.DropMalformed, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun empty_isMalformed() {
        assertEquals(DnsPacketAction.DropMalformed, DnsPacketClassifier.classify(ByteArray(0)))
    }

    @Test
    fun totalLengthGreaterThanBuffer_isMalformed() {
        // Header declares totalLen=400 but only 300 bytes were read.
        val pkt = ipv4Packet(protocol = 17, srcPort = 45000, dstPort = 53, payloadSize = 300)
        // Rewrite totalLen (bytes 2-3) to 400, larger than the supplied bytes.
        pkt[2] = ((400 shr 8) and 0xFF).toByte()
        pkt[3] = (400 and 0xFF).toByte()
        assertEquals(DnsPacketAction.DropMalformed, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun truncatedUdp_isMalformed() {
        // ihl declares 20 but array only 12 bytes
        val pkt = ByteArray(12)
        pkt[0] = 0x45.toByte()
        pkt[9] = 17
        assertEquals(DnsPacketAction.DropMalformed, DnsPacketClassifier.classify(pkt))
    }

    @Test
    fun otherProtocol_isDropped() {
        val pkt = ipv4Packet(protocol = 1, srcPort = 0, dstPort = 0, payloadSize = 8)
        assertEquals(DnsPacketAction.DropMalformed, DnsPacketClassifier.classify(pkt))
    }
}
