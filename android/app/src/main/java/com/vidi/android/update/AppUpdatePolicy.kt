package com.vidi.android.update

import com.google.android.play.core.install.model.InstallStatus
import com.vidi.android.data.api.UpdatePolicyBody

/** The foreground update urgency derived from the Core policy. */
enum class UpdateRequirement {
    NONE,
    FLEXIBLE,
    IMMEDIATE,
}

/** Server policy cached by the foreground coordinator. */
data class AppUpdatePolicy(
    val latestVersionCode: Long?,
    val minimumVersionCode: Long?,
) {
    fun isValid(): Boolean {
        val latest = latestVersionCode ?: return false
        val minimum = minimumVersionCode ?: return false
        return latest >= 0 && minimum >= 0 && minimum <= latest
    }
}

/**
 * Decides update urgency without touching Android or network state.
 * Invalid or incomplete server data is always a safe no-op.
 */
fun decideUpdateRequirement(
    currentVersionCode: Long,
    latestVersionCode: Long?,
    minimumVersionCode: Long?,
): UpdateRequirement {
    val policy = AppUpdatePolicy(latestVersionCode, minimumVersionCode)
    if (currentVersionCode < 0 || !policy.isValid()) {
        return UpdateRequirement.NONE
    }

    val latest = latestVersionCode!!
    val minimum = minimumVersionCode!!
    return when {
        currentVersionCode >= latest -> UpdateRequirement.NONE
        currentVersionCode < minimum -> UpdateRequirement.IMMEDIATE
        else -> UpdateRequirement.FLEXIBLE
    }
}

enum class UpdatePolicyResponseKind {
    VALID,
    DISABLED,
    MALFORMED,
}

data class UpdatePolicyResolution(
    val policy: AppUpdatePolicy?,
    val kind: UpdatePolicyResponseKind,
)

/** Preserves a valid cache for malformed data but clears it for explicit disablement. */
fun resolveUpdatePolicyResponse(
    body: UpdatePolicyBody?,
    cachedPolicy: AppUpdatePolicy?,
): UpdatePolicyResolution {
    if (body == null) {
        return UpdatePolicyResolution(null, UpdatePolicyResponseKind.DISABLED)
    }
    val candidate = AppUpdatePolicy(
        latestVersionCode = body.latest_version_code,
        minimumVersionCode = body.minimum_version_code,
    )
    return if (candidate.isValid()) {
        UpdatePolicyResolution(candidate, UpdatePolicyResponseKind.VALID)
    } else {
        UpdatePolicyResolution(cachedPolicy, UpdatePolicyResponseKind.MALFORMED)
    }
}

const val FLEXIBLE_PROMPT_SUPPRESSION_MS = 12L * 60L * 60L * 1000L
const val UPDATE_POLICY_REFRESH_INTERVAL_MS = 15L * 60L * 1000L

/** Returns true when a foreground policy refresh attempt is due. */
fun shouldRefreshUpdatePolicy(
    nowMillis: Long,
    lastAttemptMillis: Long?,
    requestInFlight: Boolean = false,
    refreshIntervalMillis: Long = UPDATE_POLICY_REFRESH_INTERVAL_MS,
): Boolean {
    if (requestInFlight || refreshIntervalMillis < 0) return false
    val lastAttempt = lastAttemptMillis ?: return true
    return nowMillis < lastAttempt || nowMillis - lastAttempt >= refreshIntervalMillis
}

/** Returns true only while the persisted flexible-prompt suppression is active. */
fun isFlexiblePromptSuppressed(
    nowMillis: Long,
    suppressedUntilMillis: Long?,
): Boolean = suppressedUntilMillis?.let { it > nowMillis } == true

fun flexiblePromptSuppressionUntil(nowMillis: Long): Long =
    nowMillis + FLEXIBLE_PROMPT_SUPPRESSION_MS

/** Framework-independent actions after AppUpdateManager reports its state. */
enum class PlayUpdateAction {
    NONE,
    START_FLEXIBLE,
    START_IMMEDIATE,
    RESUME_IMMEDIATE,
    SHOW_REQUIRED,
}

/**
 * Converts Play availability/allowance into a coordinator action.
 * The caller decides whether a fresh immediate flow may be opened after a
 * cancellation; this function only describes the available state.
 */
fun decidePlayUpdateAction(
    requirement: UpdateRequirement,
    updateAvailable: Boolean,
    immediateInProgress: Boolean,
    flexibleAllowed: Boolean,
    immediateAllowed: Boolean,
    flexiblePromptSuppressed: Boolean = false,
): PlayUpdateAction = when (requirement) {
    UpdateRequirement.NONE -> PlayUpdateAction.NONE
    UpdateRequirement.FLEXIBLE -> {
        if (updateAvailable && flexibleAllowed && !flexiblePromptSuppressed) {
            PlayUpdateAction.START_FLEXIBLE
        } else {
            PlayUpdateAction.NONE
        }
    }
    UpdateRequirement.IMMEDIATE -> when {
        immediateInProgress && immediateAllowed -> PlayUpdateAction.RESUME_IMMEDIATE
        updateAvailable && immediateAllowed -> PlayUpdateAction.START_IMMEDIATE
        else -> PlayUpdateAction.SHOW_REQUIRED
    }
}

/** Extracted for JVM coverage of the flexible-download completion edge. */
fun flexibleUpdateReady(installStatus: Int): Boolean =
    installStatus == InstallStatus.DOWNLOADED
