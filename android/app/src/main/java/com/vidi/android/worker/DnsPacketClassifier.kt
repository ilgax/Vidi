package com.vidi.android.worker

/**
 * Parses a raw packet read from the Vidi TUN interface and classifies it into
 * an action without doing network I/O. Browser metadata is optional and is
 * attached by the single reader before work enters the concurrent DoH pool.
 */
internal sealed interface DnsPacketAction {
    data class ForwardDns(
        val packet: ByteArray,
        val browserMetadata: BrowserAwareDnsMetadata? = null,
    ) : DnsPacketAction

    data object RejectTcp : DnsPacketAction
    data object RejectUdp : DnsPacketAction
    data object DropNonIpv4 : DnsPacketAction
    data object DropMalformed : DnsPacketAction
}

internal object DnsPacketClassifier {
    const val DNS_PORT = 53
    const val IPV4_HEADER_MIN = 20
    const val UDP_HEADER_LEN = 8
    const val IPV6_HEADER_LEN = 40

    fun classify(packet: ByteArray): DnsPacketAction {
        if (packet.isEmpty()) return DnsPacketAction.DropMalformed
        val version = (packet[0].toInt() and 0xF0) shr 4
        return when (version) {
            4 -> classifyIpv4(packet)
            6 -> classifyIpv6(packet)
            else -> DnsPacketAction.DropNonIpv4
        }
    }

    fun dnsPayload(forward: DnsPacketAction.ForwardDns): ByteArray? {
        val packet = forward.packet
        if (packet.isEmpty()) return null
        val version = (packet[0].toInt() and 0xF0) shr 4
        val headerOffset = when (version) {
            4 -> (packet[0].toInt() and 0x0F) * 4
            6 -> IPV6_HEADER_LEN
            else -> return null
        }
        val payloadOffset = headerOffset + UDP_HEADER_LEN
        if (payloadOffset > packet.size) return null
        return packet.copyOfRange(payloadOffset, packet.size)
    }

    private fun classifyIpv4(packet: ByteArray): DnsPacketAction {
        val ihl = (packet[0].toInt() and 0x0F) * 4
        if (ihl < IPV4_HEADER_MIN || ihl > packet.size) return DnsPacketAction.DropMalformed
        if (packet.size < ihl + 4) return DnsPacketAction.DropMalformed
        val totalLen = ((packet[2].toInt() and 0xFF) shl 8) or (packet[3].toInt() and 0xFF)
        if (totalLen < ihl || totalLen > packet.size) return DnsPacketAction.DropMalformed
        val protocol = packet[9].toInt()
        val dstPort = ((packet[ihl + 2].toInt() and 0xFF) shl 8) or
            (packet[ihl + 3].toInt() and 0xFF)
        return when (protocol) {
            17 -> classifyUdpPayload(packet, ihl, dstPort)
            6 -> DnsPacketAction.RejectTcp
            else -> DnsPacketAction.DropMalformed
        }
    }

    private fun classifyIpv6(packet: ByteArray): DnsPacketAction {
        if (packet.size < IPV6_HEADER_LEN) return DnsPacketAction.DropMalformed
        val nextHeader = packet[6].toInt() and 0xFF
        if (nextHeader != 17) return DnsPacketAction.DropMalformed
        if (packet.size < IPV6_HEADER_LEN + UDP_HEADER_LEN) return DnsPacketAction.DropMalformed
        val dstPort = ((packet[42].toInt() and 0xFF) shl 8) or
            (packet[43].toInt() and 0xFF)
        return classifyUdpPayload(packet, IPV6_HEADER_LEN, dstPort)
    }

    private fun classifyUdpPayload(
        packet: ByteArray,
        headerOffset: Int,
        dstPort: Int,
    ): DnsPacketAction {
        if (dstPort != DNS_PORT) return DnsPacketAction.RejectUdp
        val payloadOffset = headerOffset + UDP_HEADER_LEN
        if (payloadOffset > packet.size) return DnsPacketAction.DropMalformed
        return DnsPacketAction.ForwardDns(packet.copyOf())
    }
}
