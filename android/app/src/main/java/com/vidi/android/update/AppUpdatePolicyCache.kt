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

    /** Clears all policy state owned by the enrollment that just disappeared. */
    fun clearForUnenrollment() {
        preferences.edit()
            .remove(LATEST_KEY)
            .remove(MINIMUM_KEY)
            .remove(POLICY_REFRESH_ATTEMPT_KEY)
            .remove(FLEXIBLE_SUPPRESSED_UNTIL_KEY)
            .apply()
    }

    fun readLastPolicyRefreshAttemptAt(): Long? =
        if (preferences.contains(POLICY_REFRESH_ATTEMPT_KEY)) {
            preferences.getLong(POLICY_REFRESH_ATTEMPT_KEY, 0L)
        } else {
            null
        }

    fun writePolicyRefreshAttemptAt(timestampMillis: Long) {
        preferences.edit().putLong(POLICY_REFRESH_ATTEMPT_KEY, timestampMillis).apply()
    }

    fun readFlexiblePromptSuppressedUntil(): Long? =
        if (preferences.contains(FLEXIBLE_SUPPRESSED_UNTIL_KEY)) {
            preferences.getLong(FLEXIBLE_SUPPRESSED_UNTIL_KEY, 0L)
        } else {
            null
        }

    fun suppressFlexiblePrompt(nowMillis: Long) {
        preferences.edit()
            .putLong(FLEXIBLE_SUPPRESSED_UNTIL_KEY, flexiblePromptSuppressionUntil(nowMillis))
            .apply()
    }

    private companion object {
        const val FILE_NAME = "app_update_policy"
        const val LATEST_KEY = "latest_version_code"
        const val MINIMUM_KEY = "minimum_version_code"
        const val POLICY_REFRESH_ATTEMPT_KEY = "policy_refresh_attempt_at"
        const val FLEXIBLE_SUPPRESSED_UNTIL_KEY = "flexible_prompt_suppressed_until"
    }
}
