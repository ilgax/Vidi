package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Test

class IntegrityWorkPolicyTest {

    @Test
    fun networkNullRetries() {
        assertEquals(
            IntegrityWorkDecision.RETRY,
            IntegrityWorkPolicy.decideForResponse(null),
        )
    }

    @Test
    fun successStatusIsSuccess() {
        for (code in listOf(200, 201, 204)) {
            assertEquals(
                IntegrityWorkDecision.SUCCESS,
                IntegrityWorkPolicy.decideForResponse(code),
            )
        }
    }

    @Test
    fun challengeConflictIsSuccess() {
        // 409 means the challenge was already consumed (replay/duplicate):
        // the job is done, retrying would only re-request a fresh challenge.
        assertEquals(
            IntegrityWorkDecision.SUCCESS,
            IntegrityWorkPolicy.decideForResponse(409),
        )
    }

    @Test
    fun serviceUnavailableRetriesLater() {
        assertEquals(
            IntegrityWorkDecision.RETRY,
            IntegrityWorkPolicy.decideForResponse(503),
        )
    }

    @Test
    fun clientErrorsArePermanent() {
        for (code in listOf(400, 401, 403, 422)) {
            assertEquals(
                IntegrityWorkDecision.PERMANENT,
                IntegrityWorkPolicy.decideForResponse(code),
            )
        }
    }

    @Test
    fun serverErrorsRetry() {
        for (code in listOf(500, 502, 504)) {
            assertEquals(
                IntegrityWorkDecision.RETRY,
                IntegrityWorkPolicy.decideForResponse(code),
            )
        }
    }
}
