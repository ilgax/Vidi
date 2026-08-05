package com.vidi.android.worker

import com.vidi.android.data.api.ScreenTimeRequest
import java.time.Instant
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ScreenTimeRequestSchedulerTest {
    private val requestId = "123e4567-e89b-12d3-a456-426614174000"

    @Test
    fun heartbeatReconciliationUsesTheRequestWorkKey() {
        val rangeStart = "2026-03-29T00:00:00+01:00"
        val rangeEnd = "2026-03-29T03:00:00+02:00"
        val expiresAt = "2026-03-29T03:10:00+02:00"
        val fromHeartbeat = ScreenTimeRequestParser.fromHeartbeat(
            ScreenTimeRequest(requestId, rangeStart, rangeEnd, expiresAt),
        )

        assertNotNull(fromHeartbeat)
        assertEquals(
            ScreenTimeRequestScheduler.uniqueWorkName(requestId),
            ScreenTimeRequestScheduler.uniqueWorkName(requireNotNull(fromHeartbeat).id),
        )
        assertEquals(rangeEnd, requireNotNull(fromHeartbeat).range_end)
    }

    @Test
    fun boundaryAndDstValuesRemainValidWithoutClientSideRangeRecalculation() {
        val range = ScreenTimeRequestParser.fromHeartbeat(
            ScreenTimeRequest(
                requestId,
                "2026-10-25T00:00:00Z",
                "2026-10-25T00:00:01Z",
                "2026-10-25T00:10:00Z",
            ),
        )

        assertNotNull(range)
        assertTrue(
            ScreenTimeRequestParser.validate(
                requireNotNull(range),
                now = Instant.parse("2026-10-25T00:00:01Z"),
            ),
        )
    }
}
