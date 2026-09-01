package com.vidi.android.worker

import android.util.Log
import com.vidi.android.data.api.AppBlockPolicy
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.launch
import java.time.ZoneId

/**
 * The locally available inputs needed to make a notification decision.
 *
 * [trustedNow] is intentionally part of the snapshot. The notification
 * decision delegates trusted-time semantics to [AppBlockPolicyEngine], including
 * its conservative blocked result when trusted policy time is unavailable.
 */
internal data class NotificationSuppressionState(
    val policy: AppBlockPolicy,
    val trustedNow: TrustedPolicyTime,
    val usageByPackage: Map<String, AppBlockUsage> = emptyMap(),
    val protectedPackages: Set<String> = emptySet(),
    val bypassBlocking: Boolean = false,
)

internal fun shouldSuppressNotification(
    packageName: String,
    ownPackageName: String,
    state: NotificationSuppressionState?,
): Boolean {
    if (packageName.isBlank() || packageName == ownPackageName) return false
    val current = state ?: return false
    if (packageName in current.protectedPackages) return false

    val zone = runCatching { ZoneId.of(current.policy.school_timezone) }
        .getOrDefault(ZoneId.of("UTC"))
    return runCatching {
        BlockingBypassPolicy.shouldSuppressNotification(
            shouldSuppress = AppBlockPolicyEngine.evaluate(
                policy = current.policy,
                packageName = packageName,
                now = current.trustedNow,
                usage = current.usageByPackage[packageName] ?: AppBlockUsage(),
                zone = zone,
            ).blocked,
            bypassBlocking = current.bypassBlocking,
        )
    }.getOrDefault(false)
}

/**
 * Thin decision facade used by the service and directly testable without any
 * Android notification framework objects.
 */
internal class NotificationSuppressionPolicy(
    private val ownPackageName: String,
    private val stateProvider: () -> NotificationSuppressionState?,
) {
    fun shouldSuppressNotification(packageName: String): Boolean =
        runCatching {
            shouldSuppressNotification(packageName, ownPackageName, stateProvider())
        }.getOrDefault(false)
}

/**
 * Keeps the existing local app-block policy and quota state ready for the
 * notification callback. DataStore work happens off the callback thread.
 */
internal class NotificationSuppressionStateCache(
    private val protectedPackages: Set<String>,
    private val deviceStore: DeviceStore,
    private val scope: CoroutineScope,
) {
    private val quotaStore = deviceStore.appBlockQuotaStore()

    @Volatile
    private var cachedInputs: CachedInputs? = null

    private var refreshJob: Job? = null

    fun start() {
        if (refreshJob != null) return
        refreshJob = scope.launch(Dispatchers.Default) {
            try {
                // Both inputs are backed by the complete DataStore flow, so
                // policy, quota, trusted-time, and bypass writes all refresh
                // the local snapshot without polling or network work.
                deviceStore.appBlockPolicyFlow
                    .combine(deviceStore.bypassBlockingFlow) { policy, bypass ->
                        policy to bypass
                    }
                    .collectLatest { (policy, bypass) ->
                        // Do not expose a stale policy while the next local
                        // snapshot is being rebuilt. Notification suppression
                        // fails open during this small transition window.
                        cachedInputs = null
                        cachedInputs = try {
                            buildInputs(policy, bypass)
                        } catch (cancellation: CancellationException) {
                            throw cancellation
                        } catch (failure: Throwable) {
                            Log.w(
                                "NotificationSuppression",
                                "Local app-block state unavailable",
                                failure,
                            )
                            null
                        }
                    }
            } catch (cancellation: CancellationException) {
                throw cancellation
            } catch (failure: Throwable) {
                cachedInputs = null
                Log.w(
                    "NotificationSuppression",
                    "Local app-block state collector stopped",
                    failure,
                )
            }
        }
    }

    fun currentState(): NotificationSuppressionState? {
        val inputs = cachedInputs ?: return null
        return NotificationSuppressionState(
            policy = inputs.policy,
            trustedNow = inputs.clock.currentNow(),
            usageByPackage = inputs.usageByPackage,
            protectedPackages = protectedPackages,
            bypassBlocking = inputs.bypassBlocking,
        )
    }

    fun stop() {
        refreshJob?.cancel()
        refreshJob = null
        cachedInputs = null
    }

    private suspend fun buildInputs(
        policy: AppBlockPolicy?,
        bypassBlocking: Boolean,
    ): CachedInputs? {
        if (policy == null) return null
        val clock = TrustedPolicyClock()
        clock.reload(deviceStore.trustedTimeAnchor())
        val trustedNow = clock.currentNow()

        val zone = runCatching { ZoneId.of(policy.school_timezone) }
            .getOrDefault(ZoneId.of("UTC"))
        val packageNames = policy.apps
            .asSequence()
            .map { it.package_name }
            .filter(String::isNotBlank)
            .distinct()
            .toList()
        val usageByPackage = mutableMapOf<String, AppBlockUsage>()
        if (trustedNow is TrustedPolicyTime.Available) {
            for (packageName in packageNames) {
                usageByPackage[packageName] =
                    quotaStore.usage(packageName, trustedNow.instant, zone)
            }
        }
        return CachedInputs(policy, clock, usageByPackage, bypassBlocking)
    }

    private data class CachedInputs(
        val policy: AppBlockPolicy,
        val clock: TrustedPolicyClock,
        val usageByPackage: Map<String, AppBlockUsage>,
        val bypassBlocking: Boolean,
    )
}
