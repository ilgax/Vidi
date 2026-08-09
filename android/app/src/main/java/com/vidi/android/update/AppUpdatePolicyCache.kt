package com.vidi.android.update

import android.content.Context

internal class AppUpdatePolicyCache(context: Context) {
    private val preferences = context.getSharedPreferences(FILE_NAME, Context.MODE_PRIVATE)

    fun read(): AppUpdatePolicy? {
        if (!preferences.contains(LATEST_KEY) || !preferences.contains(MINIMUM_KEY)) {
            return null
        }
        return AppUpdatePolicy(
            latestVersionCode = preferences.getLong(LATEST_KEY, -1),
            minimumVersionCode = preferences.getLong(MINIMUM_KEY, -1),
        ).takeIf { it.isValid() }
    }

    fun write(policy: AppUpdatePolicy) {
        if (!policy.isValid()) return
        preferences.edit()
            .putLong(LATEST_KEY, policy.latestVersionCode!!)
            .putLong(MINIMUM_KEY, policy.minimumVersionCode!!)
            .apply()
    }

    fun clear() {
        preferences.edit()
            .remove(LATEST_KEY)
            .remove(MINIMUM_KEY)
            .apply()
    }

    private companion object {
        const val FILE_NAME = "app_update_policy"
        const val LATEST_KEY = "latest_version_code"
        const val MINIMUM_KEY = "minimum_version_code"
    }
}
