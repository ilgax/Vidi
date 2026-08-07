package com.vidi.android.worker

/**
 * Parses a raw packet read from the Vidi TUN interface and classifies it into
 * an action without doing any network I/O. Keeping this pure makes the
 * reader/worker pipeline testable without a real VpnService.
 */
internal sealed interface DnsPacketAction {
    /** A UDP query to the virtual DNS resolver; [packet] is the full IP packet (IPv4 or IPv6). */
    data class ForwardDns(val packet: ByteArray) : DnsPacketAction

    /** A TCP query to the virtual resolver; immediately RST so the caller does not wait. */
    data object RejectTcp : DnsPacketAction

    /** Non-DNS UDP traffic to the resolver; ICMP port unreachable so it fails fast. */
    data object RejectUdp : DnsPacketAction

    /** Any other non-IPv4/non-IPv6 traffic; dropped by design (unparseable link type). */
    data object DropNonIpv4 : DnsPacketAction

    /** Malformed / unparseable packet; ignore. */
    data object DropMalformed : DnsPacketAction
}

internal object DnsPacketClassifier {

    const val DNS_PORT = 53
    const val IPV4_HEADER_MIN = 20
    const val UDP_HEADER_LEN = 8
    const val IPV6_HEADER_LEN = 40

    fun classify(packet: ByteArray): DnsPacketAction {
        if (packet.size < 1) return DnsPacketAction.DropMalformed
        val version = (packet[0].toInt() and 0xF0) shr 4
        return when (version) {
            4 -> classifyIpv4(packet)
            6 -> classifyIpv6(packet)
            else -> DnsPacketAction.DropNonIpv4
        }
    }

    private fun classifyIpv4(packet: ByteArray): DnsPacketAction {
        val ihl = (packet[0].toInt() and 0x0F) * 4
        if (ihl < IPV4_HEADER_MIN || ihl > packet.size) return DnsPacketAction.DropMalformed
        val totalLen = ((packet[2].toInt() and 0xFF) shl 8) or (packet[3].toInt() and 0xFF)
        if (totalLen < ihl || totalLen > packet.size) {
            return DnsPacketAction.DropMalformed
        }
        val protocol = packet[9].toInt()
        val dstPort = ((packet[ihl + 2].toInt() and 0xFF) shl 8) or
            (packet[ihl + 3].toInt() and 0xFF)

        return when (protocol) {
            17 -> classifyUdpPayload(packet, ihl, dstPort)
            6 -> DnsPacketAction.RejectTcp
            else -> DnsPacketAction.DropMalformed
        }
    }

    /**
     * Classifies an IPv6 packet. The tunnel routes only the virtual IPv6 DNS
     * address (fd00:0:0:1::1/128), so the only v6 packets that enter it are
     * UDP queries headed for the virtual resolver. Those are forwarded like
     * their IPv4 counterparts; everything else is dropped for safety.
     */
    private fun classifyIpv6(packet: ByteArray): DnsPacketAction {
        if (packet.size < IPV6_HEADER_LEN) return DnsPacketAction.DropMalformed
        val nextHeader = packet[6].toInt() and 0xFF
        if (nextHeader != 17) return DnsPacketAction.DropMalformed
        if (packet.size < IPV6_HEADER_LEN + UDP_HEADER_LEN) {
            return DnsPacketAction.DropMalformed
        }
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
        // Copy so a reused TUN buffer can never be mutated while
        // a worker is still reading it.
        return DnsPacketAction.ForwardDns(packet.copyOf())
    }
}
