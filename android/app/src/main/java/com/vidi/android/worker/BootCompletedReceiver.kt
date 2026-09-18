package com.vidi.android.worker

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import com.vidi.android.StartupLockAction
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

class BootCompletedReceiver : BroadcastReceiver() {
    override fun onReceive(context: Context, intent: Intent) {
        if (intent.action == Intent.ACTION_LOCKED_BOOT_COMPLETED) {
            // Pre-arm the best Direct Boot-safe Secure Lock blocker before the
            // first credential unlock. This path reads only the minimal
            // device-protected marker; credential presentation is never touched.
            SecureLockDirectBoot.onLockedBoot(context)
            return
        }
        if (intent.action !in setOf(Intent.ACTION_BOOT_COMPLETED, Intent.ACTION_USER_UNLOCKED, Intent.ACTION_MY_PACKAGE_REPLACED)) {
            return
        }

        (context.applicationContext as com.vidi.android.VidiApp).initializeAfterUnlock()
        EnforcementRuntime.get(context).reconcileLock()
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
        HeartbeatWorker.triggerNow(context)
        VidiVpnService.reconcile(context, "boot_unlock_or_update")
    }
}
