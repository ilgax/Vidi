package com.vidi.android.worker

import org.xbill.DNS.DClass
import org.xbill.DNS.Message
import org.xbill.DNS.Name
import org.xbill.DNS.Record
import org.xbill.DNS.Section
import org.xbill.DNS.Type

/**
 * Builds the reserved Vidi health-probe DNS query.
 *
 * The probe exercises the real /dns-query path (proxy/TLS, device auth,
 * authorization DB, policy evaluation dependency, upstream DNS dependency)
 * with a harmless fixed question. The server only honors X-Vidi-DNS-Probe
 * for exactly this one question; anything else is rejected with 400.
 */
internal object DnsProbePayload {
    const val PROBE_QNAME = "vidi-health-check.invalid."
    const val PROBE_QTYPE = Type.A
    const val PROBE_QCLASS = DClass.IN

    /** Builds a raw probe query with a random transaction ID. */
    fun build(): ByteArray {
        val message = Message()
        message.header.id = (0..0xFFFF).random()
        val question = Record.newRecord(
            Name.fromConstantString(PROBE_QNAME),
            PROBE_QTYPE,
            PROBE_QCLASS,
        )
        message.addRecord(question, Section.QUESTION)
        return message.toWire()
    }

    /** True when [questionName] is exactly the reserved probe name (case-insensitive). */
    fun isProbeName(questionName: String): Boolean =
        questionName.equals(PROBE_QNAME, ignoreCase = true)
}
