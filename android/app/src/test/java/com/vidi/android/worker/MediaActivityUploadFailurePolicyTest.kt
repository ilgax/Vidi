package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Test

class MediaActivityUploadFailurePolicyTest {
    @Test
    fun `size mismatch splits the batch without deleting telemetry`() {
        assertEquals(
            MediaActivityUploadFailureDecision.SPLIT_AND_RETRY,
            MediaActivityUploadFailurePolicy.decide(413, 0, batchLimit = 25, intervalLimit = 400),
        )
        assertEquals(12, MediaActivityUploadFailurePolicy.halveBatchLimit(25))
        assertEquals(200, MediaActivityUploadFailurePolicy.halveIntervalLimit(400))
    }

    @Test
    fun `size mismatch at the minimum retries with backoff instead of looping`() {
        assertEquals(
            MediaActivityUploadFailureDecision.RETRY,
            MediaActivityUploadFailurePolicy.decide(413, 0, batchLimit = 1, intervalLimit = 1),
        )
    }

    @Test
    fun `unexplained validation failures retry then quarantine`() {
        assertEquals(
            MediaActivityUploadFailureDecision.RETRY,
            MediaActivityUploadFailurePolicy.decide(400, 0, batchLimit = 25, intervalLimit = 400),
        )
        assertEquals(
            MediaActivityUploadFailureDecision.RETRY,
            MediaActivityUploadFailurePolicy.decide(
                422,
                MediaActivityUploadFailurePolicy.QUARANTINE_AFTER_ATTEMPTS - 1,
                batchLimit = 25,
                intervalLimit = 400,
            ),
        )
        assertEquals(
            MediaActivityUploadFailureDecision.QUARANTINE_AND_CONTINUE,
            MediaActivityUploadFailurePolicy.decide(
                400,
                MediaActivityUploadFailurePolicy.QUARANTINE_AFTER_ATTEMPTS,
                batchLimit = 25,
                intervalLimit = 400,
            ),
        )
    }

    @Test
    fun `server and network failures retry`() {
        for (status in listOf(401, 404, 429, 500, 503)) {
            assertEquals(
                MediaActivityUploadFailureDecision.RETRY,
                MediaActivityUploadFailurePolicy.decide(status, 3, batchLimit = 25, intervalLimit = 400),
            )
        }
    }
}