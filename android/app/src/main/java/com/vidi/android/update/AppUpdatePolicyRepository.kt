package com.vidi.android.update

import android.content.Context
import android.util.Log
import com.vidi.android.data.api.ApiClient
import kotlinx.coroutines.sync.Mutex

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
 * Coroutine-safe serialization for the process-wide update-policy refresh.
 * The repository re-reads cache state while holding this lock.
 */
internal class UpdatePolicyRefreshLock {
    private val mutex = Mutex()

    suspend fun <T> withLock(block: suspend () -> T): T {
        mutex.lock()
        return try {
            block()
        } finally {
            mutex.unlock()
        }
    }
}

/**
 * Shared policy/cache access for foreground and background callers.
 *
 * This class owns only transport/cache resolution. Both callers still use the
 * framework-independent [decideUpdateRequirement] function for semantics.
 */
internal class AppUpdatePolicyRepository(context: Context) {
    private companion object {
        const val TAG = "AppUpdatePolicy"
        val refreshLock = UpdatePolicyRefreshLock()
    }

    internal val cache = AppUpdatePolicyCache(context.applicationContext)

    fun cachedPolicy(): AppUpdatePolicy? = cache.read()

    suspend fun refreshIfDue(
        nowMillis: Long = System.currentTimeMillis(),
    ): UpdatePolicyRefreshResult = refreshLock.withLock {
        // Both the persisted policy and refresh timestamp must be observed
        // after acquiring the process-wide lock. A caller waiting behind a
        // refresh therefore sees the first caller's cache/timestamp and skips
        // the duplicate network request.
        val cachedPolicy = cache.read()
        if (!shouldRefreshUpdatePolicy(
                nowMillis = nowMillis,
                lastAttemptMillis = cache.readLastPolicyRefreshAttemptAt(),
            )
        ) {
            return@withLock UpdatePolicyRefreshResult(
                policy = cachedPolicy,
                status = UpdatePolicyRefreshStatus.SKIPPED,
            )
        }

        cache.writePolicyRefreshAttemptAt(nowMillis)
        val response = runCatching { ApiClient.api.getUpdatePolicy() }
        if (response.isFailure) {
            logRefreshFailure(cachedPolicy)
            return@withLock UpdatePolicyRefreshResult(
                policy = cachedPolicy,
                status = UpdatePolicyRefreshStatus.FAILED,
            )
        }

        val httpResponse = response.getOrThrow()
        if (!httpResponse.isSuccessful) {
            logRefreshFailure(cachedPolicy)
            return@withLock UpdatePolicyRefreshResult(
                policy = cachedPolicy,
                status = UpdatePolicyRefreshStatus.FAILED,
            )
        }

        val resolution = resolveUpdatePolicyResponse(
            body = httpResponse.body()?.data,
            cachedPolicy = cachedPolicy,
        )
        when (resolution.kind) {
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
