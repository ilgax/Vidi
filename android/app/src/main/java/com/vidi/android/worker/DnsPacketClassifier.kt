package com.vidi.android.worker

/**
 * Parses a raw packet read from the Vidi TUN interface and classifies it into
 * an action without doing any network I/O. Keeping this pure makes the
 * reader/worker pipeline testable without a real VpnService.
 */
internal sealed interface DnsPacketAction {
    /** A UDP query to the virtual DNS resolver; [packet] is the full IPv4 packet. */
    data class ForwardDns(val packet: ByteArray) : DnsPacketAction

    /** A TCP query to the virtual resolver; immediately RST so the caller does not wait. */
    data object RejectTcp : DnsPacketAction

    /** Non-DNS UDP traffic to the resolver; ICMP port unreachable so it fails fast. */
    data object RejectUdp : DnsPacketAction

    /** UDP DNS query to the IPv6 virtual resolver; ICMPv6 unreachable so apps fall back to IPv4 DNS. */
    data object RejectDnsV6 : DnsPacketAction

    /** Any other non-forwarded IPv6 traffic; ICMPv6 unreachable so dual-stack callers fail v6 fast and use IPv4. */
    data object RejectIpv6 : DnsPacketAction

    /** Non-IPv4 traffic; dropped by design (no IPv6 configured on the tunnel). */
    data object DropNonIpv4 : DnsPacketAction

    /** Malformed / unparseable packet; ignore. */
    data object DropMalformed : DnsPacketAction
}

internal object DnsPacketClassifier {

    const val DNS_PORT = 53
    const val IPV4_HEADER_MIN = 20
    const val UDP_HEADER_LEN = 8

    fun classify(packet: ByteArray): DnsPacketAction {
        if (packet.size < 1) return DnsPacketAction.DropMalformed
        val version = (packet[0].toInt() and 0xF0) shr 4
        if (version == 6) {
            return classifyIpv6(packet)
        }
        if (version != 4) return DnsPacketAction.DropNonIpv4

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
            17 -> {
                if (dstPort != DNS_PORT) {
                    DnsPacketAction.RejectUdp
                } else {
                    val payloadOffset = ihl + UDP_HEADER_LEN
                    if (payloadOffset > packet.size) {
                        DnsPacketAction.DropMalformed
                    } else {
                        // Copy so a reused TUN buffer can never be mutated while
                        // a worker is still reading it.
                        DnsPacketAction.ForwardDns(packet.copyOf())
                    }
                }
            }
            6 -> DnsPacketAction.RejectTcp
            else -> DnsPacketAction.DropMalformed
        }
    }

    /**
     * Classifies an IPv6 packet. The tunnel never forwards v6: any v6 packet
     * that enters it is rejected with ICMPv6 unreachable so dual-stack callers
     * fall back to the monitored IPv4 path instead of bypassing DNS blocking.
     * UDP to the v6 virtual resolver is treated as a DNS path and rejected the
     * same way, forcing a v4 fallback.
     */
    private fun classifyIpv6(packet: ByteArray): DnsPacketAction {
        if (packet.size < IPV6_HEADER_LEN) return DnsPacketAction.DropMalformed
        val nextHeader = packet[6].toInt() and 0xFF
        if (nextHeader == 17) { // UDP
            if (packet.size < IPV6_HEADER_LEN + UDP_HEADER_LEN) {
                return DnsPacketAction.DropMalformed
            }
            val dstPort = ((packet[42].toInt() and 0xFF) shl 8) or
                (packet[43].toInt() and 0xFF)
            return if (dstPort == DNS_PORT) {
                DnsPacketAction.RejectDnsV6
            } else {
                DnsPacketAction.RejectIpv6
            }
        }
        // TCP (6), ICMPv6 (58), or anything else — never forwarded, fail fast.
        return DnsPacketAction.RejectIpv6
    }

    const val IPV6_HEADER_LEN = 40
}
