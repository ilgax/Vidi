package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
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
    fun `validation failures bisect before any quarantine`() {
        for (status in listOf(400, 422)) {
            assertEquals(
                MediaActivityUploadFailureDecision.SPLIT_AND_RETRY,
                MediaActivityUploadFailurePolicy.decide(status, 0, batchLimit = 25, intervalLimit = 400),
            )
            assertEquals(
                MediaActivityUploadFailureDecision.SPLIT_AND_RETRY,
                MediaActivityUploadFailurePolicy.decide(status, 0, batchLimit = 2, intervalLimit = 1),
            )
            assertEquals(
                MediaActivityUploadFailureDecision.SPLIT_AND_RETRY,
                MediaActivityUploadFailurePolicy.decide(status, 5, batchLimit = 1, intervalLimit = 2),
            )
        }
    }

    @Test
    fun `only the minimum unit quarantines and only after retries`() {
        assertFalse(MediaActivityUploadFailurePolicy.canSplit(1, 1))
        for (status in listOf(400, 422)) {
            assertEquals(
                MediaActivityUploadFailureDecision.RETRY,
                MediaActivityUploadFailurePolicy.decide(
                    status,
                    MediaActivityUploadFailurePolicy.QUARANTINE_AFTER_ATTEMPTS - 1,
                    batchLimit = 1,
                    intervalLimit = 1,
                ),
            )
            assertEquals(
                MediaActivityUploadFailureDecision.QUARANTINE_AND_CONTINUE,
                MediaActivityUploadFailurePolicy.decide(
                    status,
                    MediaActivityUploadFailurePolicy.QUARANTINE_AFTER_ATTEMPTS,
                    batchLimit = 1,
                    intervalLimit = 1,
                ),
            )
        }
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

    @Test
    fun `split decision is available while any unit can shrink`() {
        assertTrue(MediaActivityUploadFailurePolicy.canSplit(25, 400))
        assertTrue(MediaActivityUploadFailurePolicy.canSplit(2, 1))
        assertTrue(MediaActivityUploadFailurePolicy.canSplit(1, 2))
    }
}