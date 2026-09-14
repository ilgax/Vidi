package com.vidi.android.worker

import com.vidi.android.data.api.ScreenTimeRequest
import com.vidi.android.data.local.ScreenTimeCompletionLedger
import java.io.File
import kotlinx.coroutines.runBlocking
import org.junit.Assert.*
import org.junit.Test

class OverviewUsageRefreshTest {
    @Test fun usageNudgeUsesAuthenticatedHeartbeatInsteadOfPushAuthority() = runBlocking {
        var checkins = 0
        VpnRecoveryNudge.handle("checkin", true,
            showNotification = { fail("usage refresh needs no notification"); false },
            fetch = { fail("ordinary nudge must use the heartbeat worker"); null },
            accept = { fail("push must not supply usage commands") },
            fallback = { checkins++ },
        )
        assertEquals(1, checkins)
        assertTrue(source("worker/VpnRecoveryNudge.kt").contains("fallback = { HeartbeatWorker.triggerNow(context) }"))
        assertTrue(source("worker/HeartbeatWorker.kt").contains("ScreenTimeRequestScheduler.enqueue(applicationContext, request)"))
    }

    @Test fun duplicateAuthenticatedRequestsKeepOneWorkItemAndCompletedRequestsStayCompleted() {
        val request = ScreenTimeRequest(
            "123e4567-e89b-12d3-a456-426614174000",
            "2026-09-14T00:00:00Z", "2026-09-14T12:00:00Z", "2026-09-14T12:10:00Z",
        )
        val first = requireNotNull(ScreenTimeRequestParser.fromHeartbeat(request))
        val duplicate = requireNotNull(ScreenTimeRequestParser.fromHeartbeat(request.copy()))
        assertEquals(ScreenTimeRequestScheduler.uniqueWorkName(first.id), ScreenTimeRequestScheduler.uniqueWorkName(duplicate.id))
        val ledger = ScreenTimeCompletionLedger.mark(emptyList(), first.id)
        assertTrue(ScreenTimeCompletionLedger.contains(ledger, duplicate.id))
        val scheduler = source("worker/ScreenTimeRequestScheduler.kt")
        assertTrue(scheduler.contains("ExistingWorkPolicy.KEEP"))
        assertTrue(scheduler.contains("hasCompletedScreenTimeRequest(request.id)"))
        assertTrue(scheduler.contains("OneTimeWorkRequestBuilder<ScreenTimeWorker>()"))
        val worker = source("worker/ScreenTimeWorker.kt")
        assertTrue(worker.contains("ScreenTimeUsageCollector(applicationContext).collect(rangeStart, rangeEnd)"))
        assertTrue(worker.contains("ApiClient.api.submitScreenTime(body)"))
    }

    @Test fun periodicHeartbeatRemainsSeparateFromOnDemandScreenTimeWork() {
        assertNotEquals(HeartbeatWorker.PERIODIC_WORK_NAME, HeartbeatWorker.MANUAL_WORK_NAME)
        assertNotEquals(HeartbeatWorker.PERIODIC_WORK_NAME, ScreenTimeRequestScheduler.uniqueWorkName("request"))
        val enrollment = source("ui/screens/EnrollScreen.kt")
        assertTrue(enrollment.contains("PeriodicWorkRequestBuilder<HeartbeatWorker>"))
        assertTrue(enrollment.contains("HeartbeatWorker.PERIODIC_WORK_NAME"))
        assertTrue(enrollment.contains("ExistingPeriodicWorkPolicy.UPDATE"))
        assertFalse(source("worker/ScreenTimeRequestScheduler.kt").contains("cancelUniqueWork"))
    }

    private fun source(path: String): String {
        var directory: File? = File(System.getProperty("user.dir") ?: ".").absoluteFile
        while (directory != null) {
            for (prefix in listOf("src/main/java/com/vidi/android/", "app/src/main/java/com/vidi/android/", "android/app/src/main/java/com/vidi/android/")) {
                val file = File(directory, prefix + path)
                if (file.isFile) return file.readText()
            }
            directory = directory.parentFile
        }
        error("Android source not found: $path")
    }
}
