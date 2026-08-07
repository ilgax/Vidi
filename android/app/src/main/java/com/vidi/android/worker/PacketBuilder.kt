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

    /**
     * Builds an IPv6 DNS response for [original] (a UDP query to the virtual
     * IPv6 resolver). Preserves the IPv6 header fields, swaps source and
     * destination addresses, sets the payload length, swaps the UDP ports,
     * writes the mandatory UDP checksum computed over the IPv6 pseudo-header
     * per RFC 8200, and appends the DoH [dnsResponse] bytes.
     */
    fun buildDnsResponseV6(
        original: ByteArray,
        ipv6HeaderLen: Int,
        srcPort: Int,
        dstPort: Int,
        dnsResponse: ByteArray,
    ): ByteArray {
        val udpLen = DnsPacketClassifier.UDP_HEADER_LEN + dnsResponse.size
        val respSize = ipv6HeaderLen + udpLen
        val resp = ByteArray(respSize)

        System.arraycopy(original, 0, resp, 0, ipv6HeaderLen)
        // dst <- original src, src <- original dst
        System.arraycopy(original, 24, resp, 8, 16)
        System.arraycopy(original, 8, resp, 24, 16)
        resp[4] = ((udpLen shr 8) and 0xFF).toByte()
        resp[5] = (udpLen and 0xFF).toByte()
        resp[7] = 64 // hop limit

        resp[ipv6HeaderLen] = ((dstPort shr 8) and 0xFF).toByte()
        resp[ipv6HeaderLen + 1] = (dstPort and 0xFF).toByte()
        resp[ipv6HeaderLen + 2] = ((srcPort shr 8) and 0xFF).toByte()
        resp[ipv6HeaderLen + 3] = (srcPort and 0xFF).toByte()
        resp[ipv6HeaderLen + 4] = ((udpLen shr 8) and 0xFF).toByte()
        resp[ipv6HeaderLen + 5] = (udpLen and 0xFF).toByte()
        resp[ipv6HeaderLen + 6] = 0; resp[ipv6HeaderLen + 7] = 0

        System.arraycopy(dnsResponse, 0, resp, ipv6HeaderLen + 8, dnsResponse.size)

        val pseudo = ByteArray(40)
        System.arraycopy(resp, 8, pseudo, 0, 16)
        System.arraycopy(resp, 24, pseudo, 16, 16)
        pseudo[32] = ((udpLen shr 24) and 0xFF).toByte()
        pseudo[33] = ((udpLen shr 16) and 0xFF).toByte()
        pseudo[34] = ((udpLen shr 8) and 0xFF).toByte()
        pseudo[35] = (udpLen and 0xFF).toByte()
        pseudo[36] = 0; pseudo[37] = 0; pseudo[38] = 0
        pseudo[39] = 17 // next header: UDP

        val data = ByteArray(pseudo.size + udpLen)
        System.arraycopy(pseudo, 0, data, 0, pseudo.size)
        System.arraycopy(resp, ipv6HeaderLen, data, pseudo.size, udpLen)
        var csum = ipChecksum(data)
        if (csum == 0) csum = 0xFFFF // UDP checksum 0 means "omitted"; transmit as all-ones.
        resp[ipv6HeaderLen + 6] = ((csum shr 8) and 0xFF).toByte()
        resp[ipv6HeaderLen + 7] = (csum and 0xFF).toByte()
        return resp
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
