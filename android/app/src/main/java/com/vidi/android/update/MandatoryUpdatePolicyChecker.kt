package com.vidi.android.update

import android.content.Context
import android.util.Log
import com.vidi.android.BuildConfig
import com.vidi.android.data.api.ApiClient

/**
 * Background-only update awareness. It is deliberately independent of Play
 * Core: background execution can reconcile state, but only an Activity may
 * start the actual Google Play update flow.
 */
internal object MandatoryUpdatePolicyChecker {
    private const val TAG = "MandatoryUpdatePolicy"

    fun clearForUnenrollment(context: Context) {
        val appContext = context.applicationContext
        AppUpdatePolicyRepository(appContext).clearForUnenrollment()
        MandatoryUpdateNotification.cancel(appContext)
    }

    suspend fun refreshAndSync(
        context: Context,
        deviceId: String?,
    ) {
        val appContext = context.applicationContext
        if (deviceId.isNullOrBlank()) {
            clearForUnenrollment(appContext)
            return
        }

        // Heartbeat has already verified that this identity exists. Updating
        // the shared client here makes the authentication dependency explicit
        // for this independent policy request as well.
        ApiClient.updateDeviceId(deviceId)
        val result = AppUpdatePolicyRepository(appContext).refreshIfDue()
        val requirement = decideUpdateRequirement(
            currentVersionCode = BuildConfig.VERSION_CODE.toLong(),
            policy = result.policy,
        )
        val action = MandatoryUpdateNotification.sync(appContext, requirement)
        if (action == MandatoryUpdateNotificationAction.SHOW) {
            Log.i(
                TAG,
                "Mandatory update detected: current=${BuildConfig.VERSION_CODE} " +
                    "minimum=${result.policy?.minimumVersionCode}",
            )
        }
    }
}
