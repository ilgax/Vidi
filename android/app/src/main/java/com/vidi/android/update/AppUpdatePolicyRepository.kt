package com.vidi.android.update

import android.content.Context
import android.util.Log
import com.vidi.android.data.api.ApiClient

/** The outcome of a policy refresh attempt, kept separate from policy meaning. */
internal enum class UpdatePolicyRefreshStatus {
    SKIPPED,
    UPDATED,
    DISABLED,
    MALFORMED,
    FAILED,
}

internal data class UpdatePolicyRefreshResult(
    val policy: AppUpdatePolicy?,
    val status: UpdatePolicyRefreshStatus,
)

/**
 * Shared policy/cache access for foreground and background callers.
 *
 * This class owns only transport/cache resolution. Both callers still use the
 * framework-independent [decideUpdateRequirement] function for semantics.
 */
internal class AppUpdatePolicyRepository(context: Context) {
    private companion object {
        const val TAG = "AppUpdatePolicy"
    }

    internal val cache = AppUpdatePolicyCache(context.applicationContext)

    fun cachedPolicy(): AppUpdatePolicy? = cache.read()

    suspend fun refreshIfDue(
        nowMillis: Long = System.currentTimeMillis(),
    ): UpdatePolicyRefreshResult {
        val cachedPolicy = cache.read()
        if (!shouldRefreshUpdatePolicy(
                nowMillis = nowMillis,
                lastAttemptMillis = cache.readLastPolicyRefreshAttemptAt(),
            )
        ) {
            return UpdatePolicyRefreshResult(
                policy = cachedPolicy,
                status = UpdatePolicyRefreshStatus.SKIPPED,
            )
        }

        cache.writePolicyRefreshAttemptAt(nowMillis)
        val response = runCatching { ApiClient.api.getUpdatePolicy() }
        if (response.isFailure) {
            logRefreshFailure(cachedPolicy)
            return UpdatePolicyRefreshResult(
                policy = cachedPolicy,
                status = UpdatePolicyRefreshStatus.FAILED,
            )
        }

        val httpResponse = response.getOrThrow()
        if (!httpResponse.isSuccessful) {
            logRefreshFailure(cachedPolicy)
            return UpdatePolicyRefreshResult(
                policy = cachedPolicy,
                status = UpdatePolicyRefreshStatus.FAILED,
            )
        }

        val resolution = resolveUpdatePolicyResponse(
            body = httpResponse.body()?.data,
            cachedPolicy = cachedPolicy,
        )
        return when (resolution.kind) {
            UpdatePolicyResponseKind.DISABLED -> {
                cache.clear()
                UpdatePolicyRefreshResult(
                    policy = null,
                    status = UpdatePolicyRefreshStatus.DISABLED,
                )
            }
            UpdatePolicyResponseKind.VALID -> {
                cache.write(requireNotNull(resolution.policy))
                UpdatePolicyRefreshResult(
                    policy = resolution.policy,
                    status = UpdatePolicyRefreshStatus.UPDATED,
                )
            }
            UpdatePolicyResponseKind.MALFORMED -> {
                Log.w(TAG, "Core returned an invalid update policy; retaining the valid cache")
                UpdatePolicyRefreshResult(
                    policy = resolution.policy,
                    status = UpdatePolicyRefreshStatus.MALFORMED,
                )
            }
        }
    }

    private fun logRefreshFailure(cachedPolicy: AppUpdatePolicy?) {
        if (cachedPolicy != null) {
            Log.w(TAG, "Update policy refresh failed; retaining cached policy")
        }
    }
}
