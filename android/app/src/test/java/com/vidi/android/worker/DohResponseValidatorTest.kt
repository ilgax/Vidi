package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Test
import org.xbill.DNS.DClass
import org.xbill.DNS.Flags
import org.xbill.DNS.Message
import org.xbill.DNS.Name
import org.xbill.DNS.Rcode
import org.xbill.DNS.Record
import org.xbill.DNS.Section
import org.xbill.DNS.Type

/** Shared helpers to build real DNS messages with dnsjava. */
internal object DnsTestResponses {

    fun queryId(message: Message): Int = message.header.id

    /** Builds a valid DNS response for [query] with the given [rcode]. */
    fun responseFor(query: Message, rcode: Int): ByteArray {
        val response = Message()
        response.header.setID(query.header.id)
        response.header.setRcode(rcode)
        response.header.setFlag(Flags.QR.toInt())
        for (question in query.getSection(Section.QUESTION)) {
            response.addRecord(question, Section.QUESTION)
        }
        return response.toWire()
    }

    /** A self-contained response with the given rcode (id = 0x1234). */
    fun probeResponse(rcode: Int): ByteArray {
        val response = Message()
        response.header.setID(0x1234)
        response.header.setRcode(rcode)
        response.header.setFlag(Flags.QR.toInt()) // id field read back as Int
        val question = Record.newRecord(
            Name.fromConstantString("example.com."),
            Type.A,
            DClass.IN,
        )
        response.addRecord(question, Section.QUESTION)
        return response.toWire()
    }
}

class DohResponseValidatorTest {

    private fun query(): Pair<Message, ByteArray> {
        val message = Message()
        message.header.setID(0x1234)
        val question = Record.newRecord(
            Name.fromConstantString("example.com."),
            Type.A,
            DClass.IN,
        )
        message.addRecord(question, Section.QUESTION)
        return message to message.toWire()
    }

    @Test
    fun validResponsePasses() {
        val (query, rawQuery) = query()
        val response = DnsTestResponses.responseFor(query, Rcode.NOERROR)
        val result = DohResponseValidator.validate(response, rawQuery, 0x1234)
        assertNotNull("valid NOERROR response must pass", result)
    }

    @Test
    fun nxdomainPasses() {
        val (query, rawQuery) = query()
        val response = DnsTestResponses.responseFor(query, Rcode.NXDOMAIN)
        val result = DohResponseValidator.validate(response, rawQuery, 0x1234)
        assertNotNull("NXDOMAIN is a valid protocol response", result)
    }

    @Test
    fun refusedAndServfailPass() {
        for (rcode in intArrayOf(Rcode.REFUSED, Rcode.SERVFAIL)) {
            val (query, rawQuery) = query()
            val response = DnsTestResponses.responseFor(query, rcode)
            assertNotNull("rcode $rcode is transport success", DohResponseValidator.validate(response, rawQuery, 0x1234))
        }
    }

    @Test
    fun emptyBodyFails() {
        val (_, rawQuery) = query()
        assertNull(DohResponseValidator.validate(ByteArray(0), rawQuery, 0x1234))
        assertNull(DohResponseValidator.validate(null, rawQuery, 0x1234))
    }

    @Test
    fun tooShortBodyFails() {
        val (_, rawQuery) = query()
        assertNull(DohResponseValidator.validate(byteArrayOf(1, 2, 3), rawQuery, 0x1234))
    }

    @Test
    fun oversizedBodyFails() {
        val (_, rawQuery) = query()
        val oversized = ByteArray(DohResponseValidator.MAX_DNS_RESPONSE_BYTES + 1)
        assertNull(DohResponseValidator.validate(oversized, rawQuery, 0x1234))
    }

    @Test
    fun transactionIdMismatchFails() {
        val (query, _) = query()
        val response = DnsTestResponses.responseFor(query, Rcode.NOERROR)
        val result = DohResponseValidator.validate(response, query.toWire(), 0x9999)
        assertNull("mismatched transaction ID must fail", result)
    }

    @Test
    fun nonResponseMessageFailsQrBit() {
        val (query, rawQuery) = query()
        // Query messages have QR=0; a query can never be a valid response.
        val queryBytes = query.toWire()
        assertNull(DohResponseValidator.validate(queryBytes, rawQuery, query.header.id))
    }

    @Test
    fun queryIdExtraction() {
        val (query, raw) = query()
        assertEquals(query.header.id and 0xFFFF, DohResponseValidator.queryId(raw))
    }
}
