package com.vidi.android.worker

import com.vidi.android.data.api.AppBlockAttempt
import com.vidi.android.data.local.AppBlockAttemptLedger
import org.junit.Assert.assertEquals
import org.junit.Test

class AppBlockAttemptLedgerTest {
    private fun attempt(id: String, packageName: String = "com.example.student", reason: String = "curfew", at: String = "2026-01-01T10:00:00Z") =
        AppBlockAttempt(id, packageName, "Student", at, reason)

    @Test
    fun deduplicatesPackageAndReasonWithinFiveMinutes() {
        val first = attempt("00000000-0000-0000-0000-000000000001")
        val duplicate = attempt("00000000-0000-0000-0000-000000000002", at = "2026-01-01T10:04:59Z")
        assertEquals(1, AppBlockAttemptLedger.append(listOf(first), duplicate).size)
    }

    @Test
    fun allowsSameReasonAfterDeduplicationWindowAndAcknowledgesIds() {
        val first = attempt("00000000-0000-0000-0000-000000000001")
        val later = attempt("00000000-0000-0000-0000-000000000002", at = "2026-01-01T10:05:01Z")
        val queued = AppBlockAttemptLedger.append(listOf(first), later)
        assertEquals(2, queued.size)
        assertEquals(1, AppBlockAttemptLedger.acknowledge(queued, setOf(first.client_event_id)).size)
    }
}
