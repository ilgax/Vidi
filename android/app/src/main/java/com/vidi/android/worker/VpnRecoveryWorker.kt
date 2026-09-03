package com.vidi.android.worker

import android.content.Context
import android.net.VpnService
import android.util.Log
import androidx.work.CoroutineWorker
import androidx.work.ExistingWorkPolicy
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import com.vidi.android.data.local.DeviceStore
import java.util.concurrent.TimeUnit
import kotlinx.coroutines.flow.first

/**
 * Durable wake-up for a failed VPN establishment. When the service is alive,
 * the worker delegates to its own foreground-service handler and never starts
 * an FGS from this background context. If the process/service is gone,
 * START_STICKY remains the primary service-restart mechanism.
 *
 * This work intentionally has no network constraint: establishing the local
 * VPN does not depend on DNS or the heartbeat's network check-in.
 */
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

        val monitoringExpected = VpnMonitoringExpectation.isExpected(appContext) &&
            !deviceStore.devModeFlow.first()
        val vpnConsentGranted = if (monitoringExpected) {
            runCatching { VpnService.prepare(appContext) == null }
                .getOrElse {
                    Log.w("VpnRecoveryWorker", "Could not check VPN consent", it)
                    false
                }
        } else {
            false
        }
        VidiVpnService.recoverIfNeeded(
            context = appContext,
            snapshot = VpnRecoverySnapshot(
                enrolled = true,
                monitoringExpected = monitoringExpected,
                vpnConsentGranted = vpnConsentGranted,
                vpnActive = VidiVpnService.connectionState.value,
            ),
        )
        return Result.success()
    }
}
