package com.vidi.android.update

import android.app.Activity
import com.google.android.play.core.install.model.ActivityResult as PlayActivityResult
import com.google.android.play.core.install.model.InstallStatus
import com.vidi.android.data.api.UpdatePolicyBody

/** The foreground update urgency derived from the Core policy. */
enum class UpdateRequirement {
    NONE,
    FLEXIBLE,
    IMMEDIATE,
}

/** Update policy is meaningful only while a verified device identity exists. */
fun hasEnrolledDeviceIdentity(deviceId: String?): Boolean = !deviceId.isNullOrBlank()

/** The user-visible phase of a flexible Play update. */
enum class FlexibleUpdateState {
    IDLE,
    PROMPT_AVAILABLE,
    DOWNLOADING,
    READY_TO_INSTALL,
}

/** Events that change the coordinator's flexible-update presentation state. */
enum class FlexibleUpdateEvent {
    PLAY_UPDATE_AVAILABLE,
    USER_ACCEPTED,
    USER_DISMISSED,
    DOWNLOAD_STARTED,
    DOWNLOAD_READY,
    PLAY_FLOW_CANCELED,
    PLAY_FLOW_FAILED,
    PLAY_FLOW_NOT_STARTED,
    DOWNLOAD_FAILED,
    INSTALLED,
}

/**
 * A deterministic flexible-update state transition. The coordinator performs
 * the corresponding Play operation only when [startPlayFlow] is true.
 */
data class FlexibleUpdateTransition(
    val state: FlexibleUpdateState,
    val startPlayFlow: Boolean = false,
    val suppressPrompt: Boolean = false,
)

fun transitionFlexibleUpdate(
    current: FlexibleUpdateState,
    event: FlexibleUpdateEvent,
): FlexibleUpdateTransition = when (event) {
    FlexibleUpdateEvent.PLAY_UPDATE_AVAILABLE -> {
        if (current == FlexibleUpdateState.IDLE) {
            FlexibleUpdateTransition(FlexibleUpdateState.PROMPT_AVAILABLE)
        } else {
            FlexibleUpdateTransition(current)
        }
    }
    FlexibleUpdateEvent.USER_ACCEPTED -> {
        if (current == FlexibleUpdateState.PROMPT_AVAILABLE) {
            FlexibleUpdateTransition(
                state = FlexibleUpdateState.DOWNLOADING,
                startPlayFlow = true,
            )
        } else {
            FlexibleUpdateTransition(current)
        }
    }
    FlexibleUpdateEvent.USER_DISMISSED -> {
        if (current == FlexibleUpdateState.PROMPT_AVAILABLE) {
            FlexibleUpdateTransition(
                state = FlexibleUpdateState.IDLE,
                suppressPrompt = true,
            )
        } else {
            FlexibleUpdateTransition(current)
        }
    }
    FlexibleUpdateEvent.DOWNLOAD_STARTED -> FlexibleUpdateTransition(FlexibleUpdateState.DOWNLOADING)
    FlexibleUpdateEvent.DOWNLOAD_READY -> FlexibleUpdateTransition(FlexibleUpdateState.READY_TO_INSTALL)
    FlexibleUpdateEvent.PLAY_FLOW_CANCELED,
    FlexibleUpdateEvent.PLAY_FLOW_FAILED -> FlexibleUpdateTransition(
        state = FlexibleUpdateState.IDLE,
        suppressPrompt = true,
    )
    FlexibleUpdateEvent.PLAY_FLOW_NOT_STARTED,
    FlexibleUpdateEvent.DOWNLOAD_FAILED,
    FlexibleUpdateEvent.INSTALLED -> FlexibleUpdateTransition(FlexibleUpdateState.IDLE)
}

/** Server policy cached for foreground and background update evaluation. */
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
    // Builds at or above the minimum are left alone, even when a newer
    // release exists; only builds below the minimum are asked to update.
    return when {
        currentVersionCode >= latest -> UpdateRequirement.NONE
        currentVersionCode < minimum -> UpdateRequirement.IMMEDIATE
        else -> UpdateRequirement.NONE
    }
}

/** Evaluates a cached or freshly fetched policy using the same shared rules. */
fun decideUpdateRequirement(
    currentVersionCode: Long,
    policy: AppUpdatePolicy?,
): UpdateRequirement = decideUpdateRequirement(
    currentVersionCode = currentVersionCode,
    latestVersionCode = policy?.latestVersionCode,
    minimumVersionCode = policy?.minimumVersionCode,
)

/** The side effect required to reconcile the deterministic update notification. */
internal enum class MandatoryUpdateNotificationAction {
    SHOW,
    MIGRATE,
    CLEAR,
    KEEP,
}

/** The channel state of the notification with [MandatoryUpdateNotification.NOTIFICATION_ID]. */
internal enum class MandatoryUpdateNotificationState {
    ABSENT,
    CURRENT_CHANNEL,
    LEGACY_CHANNEL,
}

/**
 * Keeps notification lifecycle decisions framework-independent. A mandatory
 * requirement is shown when absent, migrated when it is still on the legacy
 * quiet channel, and otherwise left untouched. All other requirements clear
 * an existing mandatory notification.
 */
internal fun reconcileMandatoryUpdateNotification(
    requirement: UpdateRequirement,
    notificationState: MandatoryUpdateNotificationState,
): MandatoryUpdateNotificationAction = when {
    requirement == UpdateRequirement.IMMEDIATE &&
        notificationState == MandatoryUpdateNotificationState.ABSENT ->
        MandatoryUpdateNotificationAction.SHOW
    requirement == UpdateRequirement.IMMEDIATE &&
        notificationState == MandatoryUpdateNotificationState.LEGACY_CHANNEL ->
        MandatoryUpdateNotificationAction.MIGRATE
    requirement == UpdateRequirement.IMMEDIATE ->
        MandatoryUpdateNotificationAction.KEEP
    notificationState != MandatoryUpdateNotificationState.ABSENT ->
        MandatoryUpdateNotificationAction.CLEAR
    else -> MandatoryUpdateNotificationAction.KEEP
}

/** Backwards-compatible convenience for callers that only know presence. */
internal fun reconcileMandatoryUpdateNotification(
    requirement: UpdateRequirement,
    notificationPresent: Boolean,
): MandatoryUpdateNotificationAction = reconcileMandatoryUpdateNotification(
    requirement = requirement,
    notificationState = if (notificationPresent) {
        MandatoryUpdateNotificationState.CURRENT_CHANNEL
    } else {
        MandatoryUpdateNotificationState.ABSENT
    },
)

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

enum class FlexibleUpdateResult {
    SUCCESS,
    CANCELED,
    FAILED,
}

/** Classifies foreground flexible-update results without exposing Play errors to the UI. */
fun classifyFlexibleUpdateResult(resultCode: Int): FlexibleUpdateResult = when (resultCode) {
    Activity.RESULT_OK -> FlexibleUpdateResult.SUCCESS
    Activity.RESULT_CANCELED -> FlexibleUpdateResult.CANCELED
    PlayActivityResult.RESULT_IN_APP_UPDATE_FAILED -> FlexibleUpdateResult.FAILED
    else -> FlexibleUpdateResult.FAILED
}

/** Any non-success flexible result suppresses the next automatic prompt. */
fun shouldSuppressFlexiblePromptAfterResult(resultCode: Int): Boolean =
    classifyFlexibleUpdateResult(resultCode) != FlexibleUpdateResult.SUCCESS

/** Framework-independent actions after AppUpdateManager reports its state. */
enum class PlayUpdateAction {
    NONE,
    SHOW_FLEXIBLE_PROMPT,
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
    flexibleUpdateState: FlexibleUpdateState = FlexibleUpdateState.IDLE,
    flexibleFlowActive: Boolean = false,
): PlayUpdateAction = when (requirement) {
    UpdateRequirement.NONE -> PlayUpdateAction.NONE
    UpdateRequirement.FLEXIBLE -> {
        if (
            updateAvailable &&
                flexibleAllowed &&
                !flexiblePromptSuppressed &&
                flexibleUpdateState == FlexibleUpdateState.IDLE &&
                !flexibleFlowActive
        ) {
            PlayUpdateAction.SHOW_FLEXIBLE_PROMPT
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

/** Extracted for foreground recovery when a flexible update is already downloading. */
fun flexibleUpdateInProgress(installStatus: Int): Boolean =
    installStatus == InstallStatus.PENDING || installStatus == InstallStatus.DOWNLOADING
