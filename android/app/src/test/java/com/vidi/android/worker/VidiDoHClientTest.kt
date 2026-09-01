package com.vidi.android.worker

import kotlinx.coroutines.runBlocking
import okhttp3.Call
import okhttp3.Callback
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.Protocol
import okhttp3.Request
import okhttp3.Response
import okhttp3.ResponseBody.Companion.toResponseBody
import okio.Timeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.xbill.DNS.DClass
import org.xbill.DNS.Flags
import org.xbill.DNS.Message
import org.xbill.DNS.Name
import org.xbill.DNS.Rcode
import org.xbill.DNS.Record
import org.xbill.DNS.Section
import org.xbill.DNS.Type

class VidiDoHClientTest {
    @Test
    fun probe204IsSuccess() = runBlocking {
        val outcome = client(status = 204).query(query(), isProbe = true)
        assertTrue(outcome is DohCallOutcome.Success)
        assertEquals(0, (outcome as DohCallOutcome.Success).rawDnsResponse.size)
    }

    @Test
    fun normal204IsEligibleInfrastructure() = runBlocking {
        val outcome = client(status = 204).query(query())
        assertEquals(
            FailOpenEligibleReason.MISSING_RESPONSE_BODY,
            (outcome as DohCallOutcome.EligibleInfrastructure).reason,
        )
    }

    @Test
    fun probe401And429AreFailClosed() = runBlocking {
        for (status in intArrayOf(401, 429)) {
            val outcome = client(status).query(query(), isProbe = true)
            assertEquals(status, (outcome as DohCallOutcome.FailClosed).statusCode)
        }
    }

    @Test
    fun probe503IsEligibleInfrastructure() = runBlocking {
        val outcome = client(status = 503).query(query(), isProbe = true)
        assertEquals(
            FailOpenEligibleReason.HTTP_5XX,
            (outcome as DohCallOutcome.EligibleInfrastructure).reason,
        )
    }

    @Test
    fun normalValidDns200IsSuccess() = runBlocking {
        val rawQuery = query()
        val response = responseFor(rawQuery, Rcode.NOERROR)
        val outcome = client(status = 200, body = response).query(rawQuery)
        assertEquals(response.toList(), (outcome as DohCallOutcome.Success).rawDnsResponse.toList())
    }

    @Test
    fun normalEmptyAndMalformedDns200AreEligibleInfrastructure() = runBlocking {
        val rawQuery = query()
        val empty = client(status = 200, body = ByteArray(0)).query(rawQuery)
        assertEquals(
            FailOpenEligibleReason.MISSING_RESPONSE_BODY,
            (empty as DohCallOutcome.EligibleInfrastructure).reason,
        )

        val malformed = client(status = 200, body = byteArrayOf(1, 2, 3)).query(rawQuery)
        assertEquals(
            FailOpenEligibleReason.MALFORMED_RESPONSE,
            (malformed as DohCallOutcome.EligibleInfrastructure).reason,
        )
    }

    @Test
    fun confirmedBrowsingCarriesFrozenArrivalMetadataButProbeCarriesNone() = runBlocking {
        var normalRequest: Request? = null
        val arrivedAsReddit = browsingMetadata("reddit.com", 1_000L)
        val newerWorkerTimeGoogle = browsingMetadata("google.com", 2_000L)
        val client = VidiDoHClient(
            callFactory = { request ->
                normalRequest = request
                FixedResponseCall(
                    Response.Builder()
                        .request(request)
                        .protocol(Protocol.HTTP_1_1)
                        .code(204)
                        .message("test")
                        .body(ByteArray(0).toResponseBody("application/dns-message".toMediaType()))
                        .build(),
                )
            },
            authHeader = { "device-id" },
            baseUrl = "https://example.test/",
            // This represents foreground state that changed while the DNS work
            // item waited in the queue. Production must never consult it.
            browserAwareDnsMetadata = { newerWorkerTimeGoogle },
        )

        (client as BrowserMetadataAwareDoHGateway).query(
            query(),
            isProbe = false,
            browserMetadata = arrivedAsReddit,
        )
        assertEquals("browsing", normalRequest?.header(VidiDoHClient.CLASSIFICATION_HEADER))
        assertEquals("90", normalRequest?.header(VidiDoHClient.CONFIDENCE_HEADER))
        assertEquals("com.android.chrome", normalRequest?.header(VidiDoHClient.FOREGROUND_PACKAGE_HEADER))
        assertEquals("reddit.com", normalRequest?.header(VidiDoHClient.BROWSING_SITE_HEADER))
        assertEquals("1000", normalRequest?.header(VidiDoHClient.FOREGROUND_OBSERVED_AT_HEADER))

        normalRequest = null
        (client as BrowserMetadataAwareDoHGateway).query(
            query(),
            isProbe = true,
            browserMetadata = arrivedAsReddit,
        )
        assertEquals("1", normalRequest?.header(VidiDoHClient.PROBE_HEADER))
        assertNull(normalRequest?.header(VidiDoHClient.CLASSIFICATION_HEADER))
        assertNull(normalRequest?.header(VidiDoHClient.FOREGROUND_PACKAGE_HEADER))
    }

    @Test
    fun transportResetDelegatesWithoutChangingQueryBehavior() = runBlocking {
        var resetCalls = 0
        val client = VidiDoHClient(
            callFactory = { request ->
                FixedResponseCall(
                    Response.Builder()
                        .request(request)
                        .protocol(Protocol.HTTP_1_1)
                        .code(204)
                        .message("test")
                        .body(ByteArray(0).toResponseBody("application/dns-message".toMediaType()))
                        .build(),
                )
            },
            authHeader = { "device-id" },
            baseUrl = "https://example.test/",
            transportReset = { resetCalls++ },
        )

        client.resetTransport()

        assertEquals(1, resetCalls)
        assertTrue(client.query(query(), isProbe = true) is DohCallOutcome.Success)
    }

    private fun browsingMetadata(site: String, observedAt: Long) = BrowserAwareDnsMetadata(
        classification = DnsTrafficClassification.BROWSING,
        confidence = 0.9,
        hostname = "www.$site",
        registrableDomain = site,
        site = site,
        foregroundPackage = "com.android.chrome",
        foregroundObservedAtWallClockMs = observedAt,
        foregroundIsBrowser = true,
        clusterStartedAtWallClockMs = observedAt - 100L,
        dnsQueryCount = 3,
    )

    private fun client(status: Int, body: ByteArray = ByteArray(0)): VidiDoHClient =
        VidiDoHClient(
            callFactory = { request ->
                val response = Response.Builder()
                    .request(request)
                    .protocol(Protocol.HTTP_1_1)
                    .code(status)
                    .message("test")
                    .body(body.toResponseBody("application/dns-message".toMediaType()))
                    .build()
                FixedResponseCall(response)
            },
            authHeader = { "device-id" },
            baseUrl = "https://example.test/",
        )

    private fun query(): ByteArray {
        val message = Message()
        message.header.setID(0x1234)
        message.addRecord(
            Record.newRecord(Name.fromConstantString("example.com."), Type.A, DClass.IN),
            Section.QUESTION,
        )
        return message.toWire()
    }

    private fun responseFor(rawQuery: ByteArray, rcode: Int): ByteArray {
        val query = Message(rawQuery)
        val response = Message()
        response.header.setID(query.header.id)
        response.header.setRcode(rcode)
        response.header.setFlag(Flags.QR.toInt())
        for (question in query.getSection(Section.QUESTION)) {
            response.addRecord(question, Section.QUESTION)
        }
        return response.toWire()
    }
}

private class FixedResponseCall(
    private val response: Response,
) : Call {
    private var executed = false

    override fun request(): Request = response.request

    override fun execute(): Response {
        executed = true
        return response
    }

    override fun enqueue(responseCallback: Callback) {
        executed = true
        responseCallback.onResponse(this, response)
    }

    override fun cancel() = Unit
    override fun isExecuted(): Boolean = executed
    override fun isCanceled(): Boolean = false
    override fun timeout(): Timeout = Timeout.NONE
    override fun clone(): Call = FixedResponseCall(response)
}
