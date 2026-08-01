package com.vidi.android.data.local

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DeviceStoreCompletionLedgerTest {
    @Test
    fun completedRequestIdsSurviveRecreationOfTheLedgerValue() {
        val requestId = "123e4567-e89b-12d3-a456-426614174000"
        val persisted = ScreenTimeCompletionLedger.mark(emptyList(), requestId)
        val recreated = ScreenTimeCompletionLedger.decode(
            ScreenTimeCompletionLedger.encode(persisted),
        )

        assertTrue(ScreenTimeCompletionLedger.contains(recreated, requestId))
        assertFalse(
            ScreenTimeCompletionLedger.contains(
                recreated,
                "123e4567-e89b-12d3-a456-426614174001",
            ),
        )
    }

    @Test
    fun ledgerKeepsOnlyTheMostRecentRequestIds() {
        val ids = (0..ScreenTimeCompletionLedger.MAX_IDS).fold(emptyList<String>()) { ledger, index ->
            ScreenTimeCompletionLedger.mark(ledger, "request-$index")
        }

        assertTrue(ids.size == ScreenTimeCompletionLedger.MAX_IDS)
        assertFalse("request-0" in ids)
        assertTrue("request-${ScreenTimeCompletionLedger.MAX_IDS}" in ids)
    }
}
