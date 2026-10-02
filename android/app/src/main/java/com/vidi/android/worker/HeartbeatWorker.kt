package com.vidi.android.worker

import android.content.Context
import android.content.Intent
import android.os.Build
import android.util.Log
import android.os.UserManager
import androidx.work.CoroutineWorker
import androidx.work.Constraints
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.OutOfQuotaPolicy
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.local.BrandingImages
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.util.DeviceInfo
import com.vidi.android.ui.LauncherIcons
import com.vidi.android.update.MandatoryUpdatePolicyChecker
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first

class HeartbeatWorker(
    private val context: Context,
    workerParams: WorkerParameters
) : CoroutineWorker(context, workerParams) {

    companion object {
        const val PERIODIC_WORK_NAME = "heartbeat_worker"
        const val MANUAL_WORK_NAME = "manual_checkin"

        fun reportEnforcementHealth(context: Context) {
            // A distinct queue avoids cancelling the authenticated revision application
            // that caused this health change. This reports state; it never drives locking.
            WorkManager.getInstance(context).enqueueUniqueWork(
                "secure_lock_health", ExistingWorkPolicy.APPEND_OR_REPLACE,
                OneTimeWorkRequestBuilder<HeartbeatWorker>()
                    .setConstraints(Constraints.Builder().setRequiredNetworkType(NetworkType.CONNECTED).build())
                    .build(),
            )
        }

        fun triggerNow(context: Context) {
            val request = OneTimeWorkRequestBuilder<HeartbeatWorker>()
                .setConstraints(
                    Constraints.Builder()
                        .setRequiredNetworkType(NetworkType.CONNECTED)
                        .build(),
                )
                .setExpedited(OutOfQuotaPolicy.RUN_AS_NON_EXPEDITED_WORK_REQUEST)
                .build()
            WorkManager.getInstance(context).enqueueUniqueWork(
                MANUAL_WORK_NAME,
                ExistingWorkPolicy.REPLACE,
                request
            )
        }
    }

    override suspend fun doWork(): Result {
        val deviceStore = DeviceStore(context)
        val userSwitchRecorder = deviceStore.userSwitchRecorder()
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.S &&
            VidiVpnService.connectionState.value
        ) {
            (applicationContext.getSystemService(Context.USER_SERVICE) as? UserManager)?.let {
                userSwitchRecorder.reconcile(it.isUserForeground)
            }
        }
        val userSwitchUpload = userSwitchRecorder.snapshotForUpload()
        val deviceId = deviceStore.deviceIdFlow.first()
        
        if (deviceId.isNullOrEmpty()) {
            MandatoryUpdatePolicyChecker.clearForUnenrollment(applicationContext)
            VidiVpnService.markMonitoringNotExpected(applicationContext)
            Log.w("HeartbeatWorker", "No device ID, skipping checkin")
            return Result.failure()
        }
        ApiClient.updateDeviceId(deviceId)

        VidiVpnService.reconcile(applicationContext, "heartbeat")
        VpnRecoveryCommands.upload(applicationContext)
        DnsRetryCommands.resume(applicationContext)
        MediaActivityUploadScheduler.enqueue(applicationContext, delayMs = 0L)

        return try {
            val checkinIdentity = deviceStore.enrollmentIdentity()
            val pushToken = deviceStore.pushTokenFlow.first()
            val pendingAppBlockAttempts = deviceStore.pendingAppBlockAttempts()
            val body = CheckinRequestBody(
                os_version = DeviceInfo.osVersion,
                model = DeviceInfo.model,
                name = DeviceInfo.deviceName,
                push_token = pushToken,
                protection_health = ProtectionHealthCollector(applicationContext).collect(),
                android_user_state = userSwitchUpload.androidUserState,
                user_switch_events = userSwitchUpload.wireEvents,
                user_switch_dropped_count = userSwitchUpload.droppedCount,
                app_block_attempts = pendingAppBlockAttempts,
                local_lock_overrides = deviceStore.pendingLocalOverrides(),
            )
            val checkinStartedAt = android.os.SystemClock.elapsedRealtime()
            val response = ApiClient.api.checkin(body, deviceId)
            val outcome = checkinOutcomeFor(response.code(), response.isSuccessful)
            when (outcome) {
                CheckinOutcome.SUCCESS -> {
                    try {
                        DevSettingsRepository(applicationContext).reconcile()
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (_: Exception) {
                        // The next authenticated heartbeat retries the latest state.
                        Log.w("HeartbeatWorker", "Developer state reconciliation pending")
                    }
                    if (deviceStore.deviceIdFlow.first() != deviceId ||
                        (checkinIdentity != null && deviceStore.enrollmentIdentity() != checkinIdentity)) return Result.retry()
                    val data = response.body()?.data
                    val dnsStatus = data?.dns_status
                    if (dnsStatus != null) {
                        deviceStore.saveDnsStatus(dnsStatus)
                    }
                    data?.let { deviceStore.saveDevPortalBlocked(it.dev_portal_blocked) }
                    data?.branding?.let { branding ->
                        deviceStore.saveBranding(branding)
                        BrandingImages.prefetch(applicationContext, branding)
                        applyLauncherIcon(branding.launcher_icon)
                    }
                    data?.app_access_decisions?.forEach { AppAccessNotifications.show(applicationContext, deviceId, it) }
                    data?.app_block_policy?.let { policy ->
                        deviceStore.saveAppBlockPolicy(policy)
                    }
                    data?.media_enrollment_generation?.let { generation ->
                        // Lets a device enrolled before this field existed bind
                        // Media Activity uploads without re-enrolling.
                        deviceStore.saveEnrollmentGeneration(generation)
                    }
                    val synchronizedIdentity = deviceStore.enrollmentIdentity()
                    if (synchronizedIdentity != null && (checkinIdentity == null || checkinIdentity == synchronizedIdentity)) {
                        data?.local_lock_authorization?.let { authorization ->
                            EnforcementRuntime.get(applicationContext).syncLocalAuthorization(synchronizedIdentity, authorization)
                        }
                    }
                    data?.local_lock_override_ack?.let { deviceStore.acknowledgeLocalOverrides(it) }
                    data?.server_time?.let { raw ->
                        val serverTime = runCatching { java.time.Instant.parse(raw) }.getOrNull()
                        if (serverTime != null) {
                            val anchorElapsed = android.os.SystemClock.elapsedRealtime()
                            val trustedAnchor = TrustedPolicyClock.Anchor(
                                serverTime = serverTime,
                                elapsedRealtimeMillis = anchorElapsed,
                                bootId = SystemBootIdProvider(applicationContext).current(),
                            )
                            AppBlockMonitor.reloadTrustedTime(serverTime, anchorElapsed)
                            deviceStore.saveTrustedTimeAnchor(trustedAnchor)
                            // Media Activity projects its monotonic intervals onto
                            // this authenticated UTC anchor instead of the
                            // user-controlled device wall clock.
                            MediaActivityRuntime.get(applicationContext)
                                .updateTrustedAnchor(trustedAnchor)
                        }
                    }
                    data?.app_block_attempt_ack?.let { ack ->
                        deviceStore.acknowledgeAppBlockAttempts(
                            (ack.committed_event_ids + ack.rejected_event_ids).toSet(),
                        )
                    }
                    data?.lock?.let { desiredLock ->
                        val result =
                            EnforcementRuntime.get(applicationContext).applyAuthoritativeLock(desiredLock)
                        if (!result.applied) {
                            Log.w(
                                "HeartbeatWorker",
                                "Ignored stale authoritative lock revision ${desiredLock.revision}",
                            )
                        } else if (result.locked) {
                            LockNotification.show(
                                applicationContext,
                                result.until,
                                result.message,
                                result.imageUrl,
                            )
                        } else {
                            LockNotification.cancel(applicationContext)
                            applicationContext.sendBroadcast(
                                Intent("com.vidi.android.UNLOCK").setPackage(
                                    applicationContext.packageName,
                                ),
                            )
                        }
                    }
                    data?.vpn_recovery_request?.let { request ->
                        VpnRecoveryCommands.accept(applicationContext, request, data.server_time, deviceId,
                            fetchedSinceMs = checkinStartedAt)
                    }
                    data?.dns_retry_request?.let { request ->
                        DnsRetryCommands.accept(applicationContext, request, data.server_time, deviceId,
                            fetchedSinceMs = checkinStartedAt)
                    }
                    data?.screen_time_request?.let { request ->
                        ScreenTimeRequestScheduler.enqueue(applicationContext, request)
                    }
                    data?.user_switch_ack?.let { ack ->
                        userSwitchRecorder.acknowledge(userSwitchUpload, ack)
                    }
                    AppInventoryReporter.reportIfChanged(applicationContext, deviceId)
                    if (shouldRefreshMandatoryUpdatePolicy(outcome)) {
                        runBestEffortMandatoryUpdateRefresh(
                            refresh = {
                                MandatoryUpdatePolicyChecker.refreshAndSync(
                                    applicationContext,
                                    deviceId,
                                )
                            },
                            onFailure = { exception ->
                                Log.w(
                                    "HeartbeatWorker",
                                    "Background update-policy check failed",
                                    exception,
                                )
                            },
                        )
                    }
                    Result.success()
                }
                CheckinOutcome.DEVICE_REMOVED -> {
                    // Device removed server-side (authoritative 404 only).
                    // Authoritative unenrollment is terminal: release Secure
                    // Lock, reset the revision domain and clear the marker
                    // before erasing identity and enrollment-owned work.
                    MandatoryUpdatePolicyChecker.clearForUnenrollment(applicationContext)
                    // An unenrolled device is no longer any teacher's.
                    applyLauncherIcon(null)
                    MonitoringShutdown(
                        releaseSecureLock = {
                            EnforcementRuntime.get(applicationContext)
                                .clearForAuthoritativeUnenrollment()
                        },
                        clearIdentity = { deviceStore.clear() },
                        clearMediaActivity = {
                            MediaActivityRuntime.get(applicationContext).clear()
                            WorkManager.getInstance(context).cancelUniqueWork(
                                MediaActivityUploadScheduler.UNIQUE_WORK,
                            )
                            WorkManager.getInstance(context).cancelUniqueWork("media_asset_upload")
                        },
                        cancelHeartbeatWork = {
                            WorkManager.getInstance(context).cancelUniqueWork(PERIODIC_WORK_NAME)
                            WorkManager.getInstance(context).cancelUniqueWork(MANUAL_WORK_NAME)
                        },
                        stopVpn = {
                            VidiVpnService.markMonitoringNotExpected(context)
                            context.stopService(Intent(context, VidiVpnService::class.java))
                        }
                    ).run()
                    Result.failure()
                }
                CheckinOutcome.RETRY -> {
                    // 503/5xx backend outages and other non-404 failures must
                    // never erase local enrollment: identity stays, heartbeat
                    // work stays scheduled, VPN stays up, and the worker retries.
                    Result.retry()
                }
            }
        } catch (cancellation: CancellationException) {
            throw cancellation
        } catch (exception: Exception) {
            Log.e("HeartbeatWorker", "Checkin failed", exception)
            Result.retry()
        }
    }

    /** The launcher icon is cosmetic: a failed switch never fails the heartbeat. */
    private fun applyLauncherIcon(key: String?) {
        try {
            LauncherIcons.apply(applicationContext, key)
        } catch (failure: RuntimeException) {
            Log.w("HeartbeatWorker", "Launcher icon unchanged", failure)
        }
    }
}
