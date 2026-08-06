package com.vidi.android.worker

internal object PacketBuilder {

    fun buildDnsResponse(
        original: ByteArray, ihl: Int,
        srcPort: Int, dstPort: Int,
        dnsResponse: ByteArray
    ): ByteArray {
        val respSize = ihl + 8 + dnsResponse.size
        val resp = ByteArray(respSize)
        swapIpHeader(original, ihl, resp, 17, respSize)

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

    fun ipChecksum(header: ByteArray): Int {
        var sum = 0
        for (i in header.indices step 2) {
            val hi = (header[i].toInt() and 0xFF) shl 8
            val lo = if (i + 1 < header.size) header[i + 1].toInt() and 0xFF else 0
            sum += hi or lo
        }
        while ((sum shr 16) > 0) sum = (sum and 0xFFFF) + (sum shr 16)
        return sum.inv() and 0xFFFF
    }

    fun swapIpHeader(original: ByteArray, ihl: Int, resp: ByteArray, protocol: Int, totalLen: Int) {
        System.arraycopy(original, 0, resp, 0, ihl)
        for (i in 0..3) {
            resp[12 + i] = original[16 + i]
            resp[16 + i] = original[12 + i]
        }
        resp[2] = ((totalLen shr 8) and 0xFF).toByte()
        resp[3] = (totalLen and 0xFF).toByte()
        resp[8] = 64
        resp[9] = protocol.toByte()
        resp[10] = 0; resp[11] = 0
        val ipCsum = ipChecksum(resp.copyOfRange(0, ihl))
        resp[10] = ((ipCsum shr 8) and 0xFF).toByte()
        resp[11] = (ipCsum and 0xFF).toByte()
    }

    fun buildTcpReset(
        original: ByteArray, ihl: Int, srcPort: Int, dstPort: Int
    ): ByteArray {
        val tcpHeaderLen = 20
        val respSize = ihl + tcpHeaderLen
        val resp = ByteArray(respSize)
        swapIpHeader(original, ihl, resp, 6, respSize)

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
        resp[ihl + 12] = (tcpHeaderLen / 4 shl 4).toByte()
        resp[ihl + 13] = 0x14.toByte()
        resp[ihl + 14] = 0; resp[ihl + 15] = 0
        resp[ihl + 16] = 0; resp[ihl + 17] = 0
        resp[ihl + 18] = 0; resp[ihl + 19] = 0

        val respSrcIp = resp.copyOfRange(12, 16)
        val respDstIp = resp.copyOfRange(16, 20)
        val tcpHeader = resp.copyOfRange(ihl, resp.size)
        val tcpCsum = tcpChecksum(respSrcIp, respDstIp, tcpHeader)
        resp[ihl + 16] = ((tcpCsum shr 8) and 0xFF).toByte()
        resp[ihl + 17] = (tcpCsum and 0xFF).toByte()
        return resp
    }

    fun tcpChecksum(srcIp: ByteArray, dstIp: ByteArray, tcpHeader: ByteArray): Int {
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

    fun buildIcmpPortUnreachable(original: ByteArray, ihl: Int): ByteArray {
        val embeddedLen = (ihl + 8).coerceAtMost(original.size)
        val icmpLen = 8 + embeddedLen
        val respSize = ihl + icmpLen
        val resp = ByteArray(respSize)
        swapIpHeader(original, ihl, resp, 1, respSize)

        resp[ihl] = 3
        resp[ihl + 1] = 3
        resp[ihl + 2] = 0; resp[ihl + 3] = 0
        resp[ihl + 4] = 0; resp[ihl + 5] = 0
        resp[ihl + 6] = 0; resp[ihl + 7] = 0
        System.arraycopy(original, 0, resp, ihl + 8, embeddedLen)
        val icmpCsum = ipChecksum(resp.copyOfRange(ihl, resp.size))
        resp[ihl + 2] = ((icmpCsum shr 8) and 0xFF).toByte()
        resp[ihl + 3] = (icmpCsum and 0xFF).toByte()
        return resp
    }

    /**
     * Builds an IPv6 destination-port-unreachable (ICMPv6 type 1, code 4)
     * response for a received IPv6 packet. The device never forwards v6: any
     * v6 packet that enters the tunnel is answered with this so dual-stack
     * callers (Happy Eyeballs) fail the v6 path in one round-trip and fall
     * back to the monitored IPv4 resolver instead of hanging or bypassing.
     */
    fun buildIcmpv6Unreachable(
        original: ByteArray,
        embeddedBytes: Int = 8,
    ): ByteArray {
        val embeddedLen = (40 + embeddedBytes).coerceAtMost(original.size)
        val icmpLen = 8 + embeddedLen
        val resp = ByteArray(40 + icmpLen)

        System.arraycopy(original, 0, resp, 0, 40)
        System.arraycopy(original, 24, resp, 8, 16)   // dst <- original src
        System.arraycopy(original, 8, resp, 24, 16)   // src <- original dst
        resp[4] = ((icmpLen shr 8) and 0xFF).toByte() // v6 payload length
        resp[5] = (icmpLen and 0xFF).toByte()
        resp[6] = 58 // ICMPv6 next header
        resp[7] = 64 // hop limit
        resp[40] = 1
        resp[41] = 4
        resp[42] = 0; resp[43] = 0
        // Echoed header includes source/dest ports of the offending packet.
        System.arraycopy(
            original,
            40,
            resp,
            48,
            (embeddedBytes).coerceAtMost(original.size - 40),
        )
        // ICMPv6 checksum covers the IPv6 pseudo-header (128-bit addresses +
        // upper-layer length + next header) plus the ICMPv6 payload.
        // Layout per RFC 2460: src(0..15) dst(16..31) len(32..35) zeros(36..38) next(39)
        val pseudo = ByteArray(40)
        System.arraycopy(resp, 8, pseudo, 0, 16)
        System.arraycopy(resp, 24, pseudo, 16, 16)
        pseudo[32] = ((icmpLen shr 24) and 0xFF).toByte()
        pseudo[33] = ((icmpLen shr 16) and 0xFF).toByte()
        pseudo[34] = ((icmpLen shr 8) and 0xFF).toByte()
        pseudo[35] = (icmpLen and 0xFF).toByte()
        pseudo[36] = 0; pseudo[37] = 0; pseudo[38] = 0
        pseudo[39] = 58 // next header for ICMPv6
        val data = ByteArray(pseudo.size + icmpLen)
        System.arraycopy(pseudo, 0, data, 0, pseudo.size)
        System.arraycopy(resp, 40, data, pseudo.size, icmpLen)
        val csum = ipChecksum(data)
        resp[42] = ((csum shr 8) and 0xFF).toByte()
        resp[43] = (csum and 0xFF).toByte()
        return resp
    }

    /**
     * Builds a compact DNS SERVFAIL response (matching the incoming query
     * header, no question echo) so a failed DoH round-trip makes the caller's
     * resolver fail fast instead of stalling on the tunnel. Must not include
     * the question: DNS over UDP truncates at 512 bytes, an echoed question can
     * push a large query over the wire budget.
     */
    fun buildServFail(query: ByteArray): ByteArray {
        val qid = ((query[0].toInt() and 0xFF) shl 8) or (query[1].toInt() and 0xFF)
        val flags = query[2].toInt() and 0xFF
        val rd = if ((flags and 0x01) != 0) 0x01 else 0x00
        return byteArrayOf(
            ((qid shr 8) and 0xFF).toByte(),
            (qid and 0xFF).toByte(),
            // QR=1, RD copied from query; RCODE=SERVFAIL(2) in byte 3.
            (0x80 or rd).toByte(),
            0x02.toByte(),
            0x00, 0x00, // QDCOUNT
            0x00, 0x00, // ANCOUNT
            0x00, 0x00, // NSCOUNT
            0x00, 0x00, // ARCOUNT
        )
    }
}
