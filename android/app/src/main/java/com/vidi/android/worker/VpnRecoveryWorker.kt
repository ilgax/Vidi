package com.vidi.android.worker

import android.content.Context
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import com.vidi.android.data.local.DeviceStore
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.flow.first

/** Durable reconciliation wake; Android still decides whether an FGS start is permitted. */
class VpnRecoveryWorker(
    context: Context,
    workerParams: WorkerParameters,
) : CoroutineWorker(context, workerParams) {
    companion object {
        const val WORK_NAME = "vpn_recovery_worker"

        fun schedule(context: Context, delayMs: Long) {
            val appContext = context.applicationContext
            if (!VpnMonitoringExpectation.isExpected(appContext)) return
            WorkManager.getInstance(appContext).enqueueUniqueWork(
                WORK_NAME,
                ExistingWorkPolicy.REPLACE,
                requestForDelay(delayMs),
            )
        }

        internal fun requestForDelay(delayMs: Long) = OneTimeWorkRequestBuilder<VpnRecoveryWorker>()
            .setInitialDelay(delayMs.coerceAtLeast(0L), TimeUnit.MILLISECONDS)
            .build()

        fun cancel(context: Context) {
            WorkManager.getInstance(context.applicationContext).cancelUniqueWork(WORK_NAME)
        }
    }

    override suspend fun doWork(): Result {
        val appContext = applicationContext
        val deviceStore = DeviceStore(appContext)
        val deviceId = deviceStore.deviceIdFlow.first()
        if (deviceId.isNullOrEmpty()) {
            VidiVpnService.markMonitoringNotExpected(appContext)
            return Result.success()
        }

        VidiVpnService.reconcile(appContext, "durable_wake")
        return Result.success()
    }
}
