package com.vidi.android.worker

import com.vidi.android.data.api.*
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class DevSettingsReconcilerTest {
    private val desired = DevSettings(true, true, true, listOf("com.example.app"))
    private val state = DevState("device", 42, desired)

    @Test fun reportsOnlyAfterEverySettingIsAppliedAndReadBack() = runBlocking {
        val steps = mutableListOf<String>()
        var local = DevSettings()
        val reconciler = DevSettingsReconciler({ 41 }, { revision, settings ->
            assertEquals(42L, revision); local = settings; steps += "persist"
        }, { settings -> assertEquals(desired, settings); steps += "apply" },
            { steps += "actual"; local }, { report ->
                assertEquals(DevStateReport(42, desired), report); steps += "report"; state.copy(status = "synced")
            })
        assertEquals("synced", reconciler.reconcile(state).status)
        assertEquals(listOf("persist", "apply", "actual", "report"), steps)
    }

    @Test fun staleRevisionNeverPersistsOrApplies() = runBlocking {
        var writes = 0
        val reconciler = DevSettingsReconciler({ 43 }, { _, _ -> writes++ }, { writes++ }, { desired }, { writes++; state })
        assertTrue(runCatching { reconciler.reconcile(state) }.isFailure)
        assertEquals(0, writes)
    }

    @Test fun applyFailureCannotProduceSuccessfulReceiptAndSameRevisionCanRetry() = runBlocking {
        var fail = true
        val reports = mutableListOf<DevStateReport>()
        val reconciler = DevSettingsReconciler({ 42 }, { _, _ -> }, { if (fail) error("platform failed") },
            { desired }, { reports += it; state })
        assertTrue(runCatching { reconciler.reconcile(state) }.isFailure)
        assertEquals("device_apply_failed", reports.single().apply_error)
        fail = false
        reconciler.reconcile(state)
        assertEquals("", reports.last().apply_error)
    }

    @Test fun cancellationDoesNotConfirmUnfinishedApplication() = runBlocking {
        var receipts = 0
        val reconciler = DevSettingsReconciler({ 0 }, { _, _ -> }, { throw CancellationException() },
            { desired }, { receipts++; state })
        assertTrue(runCatching { reconciler.reconcile(state) }.exceptionOrNull() is CancellationException)
        assertEquals(0, receipts)
    }
}
