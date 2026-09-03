package com.vidi.android.worker

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.net.VpnService
import android.util.Log
import com.vidi.android.StartupLockAction
import com.vidi.android.R
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.startupLockAction
import com.vidi.android.startupLockCleanupRevision
import com.vidi.android.update.MandatoryUpdateNotification
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import java.time.ZonedDateTime

internal enum class BootRecoveryAction {
    NOOP,
    REPAIR_VPN_CONSENT,
    START_MONITORING,
}

internal fun bootRecoveryAction(
    enrolled: Boolean,
    vpnConsentGranted: Boolean,
    monitoringExpected: Boolean = true,
): BootRecoveryAction = when {
    !enrolled || !monitoringExpected -> BootRecoveryAction.NOOP
    !vpnConsentGranted -> BootRecoveryAction.REPAIR_VPN_CONSENT
    else -> BootRecoveryAction.START_MONITORING
}

class BootCompletedReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action !in setOf(Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_USER_UNLOCKED)) {
            return
        }

        val pendingResult = goAsync()
        val appContext = context.applicationContext
        CoroutineScope(SupervisorJob() + Dispatchers.IO).launch {
            try {
                recover(appContext)
            } finally {
                pendingResult.finish()
            }
        }
    }

    private suspend fun recover(context: Context) {
        val deviceStore = DeviceStore(context)
        val lockState = deviceStore.lockStateFlow.first()
        val startupNow = ZonedDateTime.now()
        when (startupLockAction(lockState, startupNow)) {
            StartupLockAction.SHOW -> {
                LockNotification.show(
                    context,
                    lockState.lockedUntil,
                    lockState.message,
                    lockState.imageUrl,
                )
            }
            StartupLockAction.CLEAR -> {
                val cleanupRevision = startupLockCleanupRevision(lockState, startupNow)
                if (cleanupRevision != null && deviceStore.clearLockStateAtRevision(cleanupRevision)) {
                    LockNotification.cancel(context)
                }
            }
            StartupLockAction.NONE -> Unit
        }

        val enrolled = !deviceStore.deviceIdFlow.first().isNullOrEmpty()
        if (!enrolled) {
            // Do not leave a notification from an identity that no longer
            // exists, and never fetch update policy without authentication.
            MandatoryUpdateNotification.cancel(context)
            return
        }
        val monitoringExpected = VpnMonitoringExpectation.isExpected(context) &&
            !deviceStore.devModeFlow.first()
        if (!monitoringExpected) return
        val vpnConsentGranted = runCatching { VpnService.prepare(context) == null }
            .getOrElse {
                Log.w("BootCompletedReceiver", "Could not check VPN consent", it)
                false
            }

        when (bootRecoveryAction(enrolled, vpnConsentGranted, monitoringExpected)) {
            BootRecoveryAction.NOOP -> return
            BootRecoveryAction.REPAIR_VPN_CONSENT -> {
                VidiVpnService.showRepairNotification(
                    context,
                    R.string.vpn_repair_notification_consent_text,
                )
                return
            }
            BootRecoveryAction.START_MONITORING -> Unit
        }

        HeartbeatWorker.triggerNow(context)
        try {
            VidiVpnService.startMonitoring(context)
        } catch (exception: RuntimeException) {
            Log.w("BootCompletedReceiver", "Android restricted VPN recovery", exception)
            VidiVpnService.showRepairNotification(
                context,
                R.string.vpn_repair_notification_restricted_text,
            )
        }
    }
}
