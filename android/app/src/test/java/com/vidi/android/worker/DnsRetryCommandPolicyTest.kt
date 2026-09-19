package com.vidi.android.worker

import com.vidi.android.data.api.DnsRetryRequest
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DnsRetryCommandPolicyTest {
    private val now = "2026-09-19T10:00:00Z"

    private fun request(expiresAt: String = "2026-09-19T10:05:00Z") =
        DnsRetryRequest(id = "0f9c2f6e-1c5a-4f2b-8f5e-6d1c2b3a4e5f", expires_at = expiresAt)

    @Test
    fun acceptsOnlyWellFormedUnexpiredFiveMinuteRequests() {
        assertTrue(DnsRetryCommandPolicy.valid(request(), now))
        assertFalse(
            "already expired requests must be rejected",
            DnsRetryCommandPolicy.valid(request("2026-09-19T09:59:59Z"), now),
        )
        assertFalse(
            "requests beyond the five-minute TTL must be rejected",
            DnsRetryCommandPolicy.valid(request("2026-09-19T10:06:00Z"), now),
        )
        assertFalse(DnsRetryCommandPolicy.valid(request(), null))
        assertFalse(DnsRetryCommandPolicy.valid(DnsRetryRequest("not-a-uuid", request().expires_at), now))
    }

    @Test
    fun completedRequestsAreNeverAcceptedAgain() {
        val stored = StoredDnsRetryRequest(request(), "identity", status = "received")
        assertTrue(
            DnsRetryCommandPolicy.shouldAccept(request().id, null, "identity", emptyList()),
        )
        assertTrue(
            "a still-received request can be resumed",
            DnsRetryCommandPolicy.shouldAccept(request().id, stored, "identity", emptyList()),
        )
        assertFalse(
            "an already-checking request must not be restarted",
            DnsRetryCommandPolicy.shouldAccept(
                request().id,
                stored.copy(status = "checking"),
                "identity",
                emptyList(),
            ),
        )
        assertFalse(
            DnsRetryCommandPolicy.shouldAccept(
                request().id, null, "identity", listOf(request().id),
            ),
        )
    }

    @Test
    fun unavailableControllerNeverReportsRecovery() {
        assertEquals(
            "an unavailable DNS controller must leave the request pending",
            "received",
            DnsRetryCommandPolicy.checkStatus(null),
        )
        assertEquals(
            "recovered",
            DnsRetryCommandPolicy.checkStatus(ForcedDnsProbeResult.RECOVERED),
        )
        assertEquals(
            "still_degraded",
            DnsRetryCommandPolicy.checkStatus(ForcedDnsProbeResult.STILL_DEGRADED),
        )
    }

    @Test
    fun failClosedProbeReportsCheckFailed() {
        assertEquals(
            "fail-closed takes the breaker out of DEGRADED and must be reported as check_failed",
            "check_failed",
            DnsRetryCommandPolicy.checkStatus(ForcedDnsProbeResult.FAIL_CLOSED),
        )
    }

    @Test
    fun terminalResultsIncludeCheckFailed() {
        assertTrue(DnsRetryCommandPolicy.isTerminal("recovered"))
        assertTrue(DnsRetryCommandPolicy.isTerminal("still_degraded"))
        assertTrue(DnsRetryCommandPolicy.isTerminal("check_failed"))
        assertFalse(DnsRetryCommandPolicy.isTerminal("received"))
        assertFalse(DnsRetryCommandPolicy.isTerminal("checking"))
    }
}