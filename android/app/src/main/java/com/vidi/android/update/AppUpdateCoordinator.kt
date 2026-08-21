package com.vidi.android.update

import android.app.Activity
import android.content.ActivityNotFoundException
import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.SystemClock
import androidx.activity.result.ActivityResult
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.IntentSenderRequest
import com.google.android.play.core.appupdate.AppUpdateInfo
import com.google.android.play.core.appupdate.AppUpdateManager
import com.google.android.play.core.appupdate.AppUpdateManagerFactory
import com.google.android.play.core.appupdate.AppUpdateOptions
import com.google.android.play.core.install.InstallState
import com.google.android.play.core.install.InstallStateUpdatedListener
import com.google.android.play.core.install.model.AppUpdateType
import com.google.android.play.core.install.model.InstallStatus
import com.google.android.play.core.install.model.UpdateAvailability
import com.vidi.android.BuildConfig
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

enum class AppUpdateGate {
    OPEN,
    REQUIRED,
}

data class AppUpdateUiState(
    val requirement: UpdateRequirement = UpdateRequirement.NONE,
    val gate: AppUpdateGate = AppUpdateGate.OPEN,
    val flexibleUpdateState: FlexibleUpdateState = FlexibleUpdateState.IDLE,
    val playUpdateAvailable: Boolean = false,
    val diagnostic: String? = null,
) {
    val isRequired: Boolean
        get() = gate == AppUpdateGate.REQUIRED

    val flexiblePromptAvailable: Boolean
        get() = flexibleUpdateState == FlexibleUpdateState.PROMPT_AVAILABLE

    val flexibleUpdateInProgress: Boolean
        get() = flexibleUpdateState == FlexibleUpdateState.DOWNLOADING

    val flexibleUpdateReady: Boolean
        get() = flexibleUpdateState == FlexibleUpdateState.READY_TO_INSTALL
}

/**
 * Coordinates Core's policy with Google Play's foreground-only update APIs.
 * It never touches WorkManager, the VPN service, heartbeat, FCM, or lock state.
 */
class AppUpdateCoordinator(
    context: Context,
    private val updateLauncher: ActivityResultLauncher<IntentSenderRequest>,
    private val manager: AppUpdateManager? = createManager(context),
) : AutoCloseable {
    private companion object {
        const val PLAY_CHECK_COOLDOWN_MS = 1_000L

        fun createManager(context: Context): AppUpdateManager? = runCatching {
            AppUpdateManagerFactory.create(context.applicationContext)
        }.getOrNull()
    }

    private val applicationContext = context.applicationContext
    private val policyRepository = AppUpdatePolicyRepository(applicationContext)
    private val cache = policyRepository.cache
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Main.immediate)
    private val _state = MutableStateFlow(AppUpdateUiState())

    val state: StateFlow<AppUpdateUiState> = _state.asStateFlow()

    private var policy: AppUpdatePolicy? = null
    private var requirement = UpdateRequirement.NONE
    private var policyRequestInFlight = false
    private var playInfoRequestInFlight = false
    private var flexibleFlowStarted = false
    private var immediateFlowStarted = false
    private var immediateFlowCanceled = false
    private var activeUpdateType: Int? = null
    private var pendingFlexibleInfo: AppUpdateInfo? = null
    private var lastPlayCheckAt = 0L
    private var closed = false
    private var policyJob: Job? = null
    private var policyGeneration = 0L
    private var installFlowGeneration = 0L

    private val installStateListener = InstallStateUpdatedListener { installState ->
        handleInstallState(installState)
    }

    init {
        manager?.registerListener(installStateListener)
    }

    /** Refreshes policy when due and checks Play state on foreground entry. */
    fun onStart() {
        refreshPolicy(allowImmediateStart = true)
    }

    /** Refreshes policy when due and resumes interrupted Play flows foregrounded. */
    fun onResume() {
        if (closed) return
        refreshPolicy(allowImmediateStart = true)
    }

    fun retryRequiredUpdate() {
        if (closed) return
        immediateFlowCanceled = false
        immediateFlowStarted = false
        if (activeUpdateType == AppUpdateType.IMMEDIATE) {
            activeUpdateType = null
        }
        refreshPolicy(allowImmediateStart = true)
    }

    /**
     * Removes every update side effect owned by an enrollment that no longer
     * exists. The generation guard prevents a late network/Play callback from
     * reintroducing a gate into the setup UI.
     */
    fun clearForUnenrollment() {
        if (closed) return
        policyGeneration += 1
        policyJob?.cancel()
        policyJob = null
        policyRequestInFlight = false
        playInfoRequestInFlight = false
        policy = null
        requirement = UpdateRequirement.NONE
        flexibleFlowStarted = false
        immediateFlowStarted = false
        immediateFlowCanceled = false
        activeUpdateType = null
        pendingFlexibleInfo = null
        lastPlayCheckAt = 0L
        policyRepository.clearForUnenrollment()
        MandatoryUpdateNotification.cancel(applicationContext)
        _state.value = AppUpdateUiState()
    }

    /** Starts a user-approved flexible Play flow; the UI never touches Play APIs directly. */
    fun acceptFlexibleUpdate() {
        if (closed) return
        val transition = applyFlexibleEvent(FlexibleUpdateEvent.USER_ACCEPTED)
        if (!transition.startPlayFlow) return

        val info = pendingFlexibleInfo
        pendingFlexibleInfo = null
        if (info == null) {
            flexibleFlowStarted = false
            applyFlexibleEvent(
                FlexibleUpdateEvent.PLAY_FLOW_NOT_STARTED,
                diagnostic = "flexible update information expired",
            )
            checkPlayInfo(allowImmediateStart = false)
            return
        }
        startUpdateFlow(info, AppUpdateType.FLEXIBLE)
    }

    /** Treats closing the app-owned prompt exactly like choosing Later. */
    fun dismissFlexibleUpdate() {
        if (closed || !_state.value.flexiblePromptAvailable) return
        pendingFlexibleInfo = null
        applyFlexibleEvent(FlexibleUpdateEvent.USER_DISMISSED)
    }

    fun completeFlexibleUpdate() {
        val activeManager = manager ?: return
        if (!_state.value.flexibleUpdateReady) return

        _state.value = _state.value.copy(diagnostic = null)
        activeManager.completeUpdate()
            .addOnFailureListener { error ->
                _state.value = _state.value.copy(
                    diagnostic = error.message ?: "flexible update completion failed",
                )
            }
    }

    fun onUpdateResult(result: ActivityResult) {
        onUpdateResult(result.resultCode)
    }

    fun onUpdateResult(resultCode: Int) {
        val updateType = activeUpdateType ?: when (requirement) {
            UpdateRequirement.IMMEDIATE -> AppUpdateType.IMMEDIATE
            UpdateRequirement.FLEXIBLE -> AppUpdateType.FLEXIBLE
            UpdateRequirement.NONE -> null
        }
        activeUpdateType = null
        when (updateType) {
            AppUpdateType.IMMEDIATE -> {
                immediateFlowStarted = false
                if (resultCode != Activity.RESULT_OK) {
                    immediateFlowCanceled = true
                    showRequired("immediate update canceled")
                } else {
                    immediateFlowCanceled = false
                }
            }
            AppUpdateType.FLEXIBLE -> {
                flexibleFlowStarted = false
                pendingFlexibleInfo = null
                if (resultCode != Activity.RESULT_OK) {
                    val flexibleResult = classifyFlexibleUpdateResult(resultCode)
                    applyFlexibleEvent(
                        event = if (flexibleResult == FlexibleUpdateResult.CANCELED) {
                            FlexibleUpdateEvent.PLAY_FLOW_CANCELED
                        } else {
                            FlexibleUpdateEvent.PLAY_FLOW_FAILED
                        },
                        diagnostic = when (flexibleResult) {
                            FlexibleUpdateResult.CANCELED -> "flexible update canceled"
                            FlexibleUpdateResult.FAILED -> "flexible update flow failed"
                            FlexibleUpdateResult.SUCCESS -> null
                        },
                    )
                }
            }
            else -> Unit
        }
    }

    /** Opens only the Play listing; it never installs an APK directly. */
    fun openPlayStore(context: Context): Boolean {
        val packageName = BuildConfig.APPLICATION_ID
        val marketIntent = Intent(
            Intent.ACTION_VIEW,
            Uri.parse("market://details?id=$packageName"),
        ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        return try {
            context.startActivity(marketIntent)
            true
        } catch (_: ActivityNotFoundException) {
            val webIntent = Intent(
                Intent.ACTION_VIEW,
                Uri.parse("https://play.google.com/store/apps/details?id=$packageName"),
            ).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
            try {
                context.startActivity(webIntent)
                true
            } catch (_: ActivityNotFoundException) {
                false
            }
        }
    }

    override fun close() {
        if (closed) return
        closed = true
        policyJob?.cancel()
        scope.coroutineContext.cancel()
        manager?.unregisterListener(installStateListener)
    }

    private fun refreshPolicy(allowImmediateStart: Boolean) {
        val generation = policyGeneration
        val cachedPolicy = policyRepository.cachedPolicy()
        cachedPolicy?.let { applyPolicy(it, allowImmediateStart, generation) }

        if (policyRequestInFlight) return
        policyRequestInFlight = true

        policyJob = scope.launch(Dispatchers.IO) {
            val refreshedPolicy = policyRepository.refreshIfDue().policy
            withContext(Dispatchers.Main.immediate) {
                if (generation != policyGeneration || closed) return@withContext
                policyRequestInFlight = false
                // A null result is meaningful: it represents disabled policy,
                // malformed data without a valid cache, or a failed request
                // without a valid cache. Apply it so stale notifications are
                // reconciled deterministically, matching the old foreground
                // fail-safe behavior.
                applyPolicy(refreshedPolicy, allowImmediateStart, generation)
            }
        }
    }

    private fun applyPolicy(
        newPolicy: AppUpdatePolicy?,
        allowImmediateStart: Boolean,
        generation: Long,
    ) {
        if (generation != policyGeneration || closed) return
        policy = newPolicy
        installFlowGeneration = generation
        requirement = decideUpdateRequirement(
            currentVersionCode = BuildConfig.VERSION_CODE.toLong(),
            policy = newPolicy,
        )
        MandatoryUpdateNotification.sync(applicationContext, requirement)
        if (requirement != UpdateRequirement.FLEXIBLE) {
            pendingFlexibleInfo = null
            flexibleFlowStarted = false
        }
        _state.value = _state.value.copy(
            requirement = requirement,
            gate = if (requirement == UpdateRequirement.IMMEDIATE) {
                AppUpdateGate.REQUIRED
            } else {
                AppUpdateGate.OPEN
            },
            flexibleUpdateState = if (requirement == UpdateRequirement.FLEXIBLE) {
                _state.value.flexibleUpdateState
            } else {
                FlexibleUpdateState.IDLE
            },
            diagnostic = null,
        )
        checkPlayInfo(allowImmediateStart, generation)
    }

    private fun checkPlayInfo(
        allowImmediateStart: Boolean,
        generation: Long = policyGeneration,
    ) {
        if (closed || playInfoRequestInFlight) return
        lastPlayCheckAt = SystemClock.elapsedRealtime()
        val activeManager = manager
        if (activeManager == null) {
            handlePlayUnavailable(generation)
            return
        }

        playInfoRequestInFlight = true
        activeManager.appUpdateInfo
            .addOnSuccessListener { info ->
                if (generation != policyGeneration || closed) return@addOnSuccessListener
                playInfoRequestInFlight = false
                handlePlayInfo(info, allowImmediateStart)
            }
            .addOnFailureListener { error ->
                if (generation != policyGeneration || closed) return@addOnFailureListener
                playInfoRequestInFlight = false
                _state.value = _state.value.copy(
                    playUpdateAvailable = false,
                    diagnostic = error.message ?: "Play update information unavailable",
                )
                if (requirement == UpdateRequirement.IMMEDIATE) {
                    showRequired("Play update information unavailable")
                }
            }
    }

    private fun handlePlayInfo(info: AppUpdateInfo, allowImmediateStart: Boolean) {
        val updateAvailable = info.updateAvailability() == UpdateAvailability.UPDATE_AVAILABLE
        val immediateInProgress =
            info.updateAvailability() == UpdateAvailability.DEVELOPER_TRIGGERED_UPDATE_IN_PROGRESS
        val downloaded = flexibleUpdateReady(info.installStatus())
        val downloading = flexibleUpdateInProgress(info.installStatus())
        if (downloaded) {
            flexibleFlowStarted = false
            pendingFlexibleInfo = null
        } else if (downloading) {
            pendingFlexibleInfo = null
        }
        val flexibleAllowed = runCatching {
            info.isUpdateTypeAllowed(AppUpdateType.FLEXIBLE)
        }.getOrDefault(false)
        val immediateAllowed = runCatching {
            info.isUpdateTypeAllowed(AppUpdateType.IMMEDIATE)
        }.getOrDefault(false)

        val flexibleState = when {
            requirement != UpdateRequirement.FLEXIBLE -> FlexibleUpdateState.IDLE
            downloaded -> FlexibleUpdateState.READY_TO_INSTALL
            downloading -> FlexibleUpdateState.DOWNLOADING
            _state.value.flexiblePromptAvailable && (!updateAvailable || !flexibleAllowed) -> {
                pendingFlexibleInfo = null
                FlexibleUpdateState.IDLE
            }
            else -> _state.value.flexibleUpdateState
        }

        _state.value = _state.value.copy(
            playUpdateAvailable = updateAvailable || immediateInProgress,
            flexibleUpdateState = flexibleState,
            diagnostic = null,
        )

        when (decidePlayUpdateAction(
            requirement = requirement,
            updateAvailable = updateAvailable,
            immediateInProgress = immediateInProgress,
            flexibleAllowed = flexibleAllowed,
            immediateAllowed = immediateAllowed,
            flexiblePromptSuppressed = isFlexiblePromptSuppressed(
                nowMillis = System.currentTimeMillis(),
                suppressedUntilMillis = cache.readFlexiblePromptSuppressedUntil(),
            ),
            flexibleUpdateState = _state.value.flexibleUpdateState,
            flexibleFlowActive = flexibleFlowStarted,
        )) {
            PlayUpdateAction.SHOW_FLEXIBLE_PROMPT -> {
                pendingFlexibleInfo = info
                applyFlexibleEvent(FlexibleUpdateEvent.PLAY_UPDATE_AVAILABLE)
            }
            PlayUpdateAction.START_IMMEDIATE -> {
                if (allowImmediateStart && !immediateFlowCanceled && !immediateFlowStarted) {
                    startUpdateFlow(info, AppUpdateType.IMMEDIATE)
                } else {
                    showRequired("required update is waiting for retry")
                }
            }
            PlayUpdateAction.RESUME_IMMEDIATE -> {
                if (!immediateFlowStarted) startUpdateFlow(info, AppUpdateType.IMMEDIATE)
            }
            PlayUpdateAction.SHOW_REQUIRED -> showRequired("required update is unavailable")
            PlayUpdateAction.NONE -> Unit
        }
    }

    private fun startUpdateFlow(info: AppUpdateInfo, updateType: Int) {
        val activeManager = manager ?: run {
            handlePlayUnavailable()
            return
        }
        val isImmediate = updateType == AppUpdateType.IMMEDIATE
        installFlowGeneration = policyGeneration
        if (isImmediate) {
            immediateFlowStarted = true
        } else {
            flexibleFlowStarted = true
            applyFlexibleEvent(FlexibleUpdateEvent.DOWNLOAD_STARTED)
        }
        activeUpdateType = updateType

        val started = runCatching {
            activeManager.startUpdateFlowForResult(
                info,
                updateLauncher,
                AppUpdateOptions.newBuilder(updateType).build(),
            )
        }.getOrDefault(false)
        if (started) return

        activeUpdateType = null

        if (isImmediate) {
            immediateFlowStarted = false
            showRequired("Play could not start the required update")
        } else {
            flexibleFlowStarted = false
            applyFlexibleEvent(
                FlexibleUpdateEvent.PLAY_FLOW_NOT_STARTED,
                diagnostic = "Play could not start the flexible update",
            )
            checkPlayInfo(allowImmediateStart = false)
        }
    }

    private fun handlePlayUnavailable(generation: Long = policyGeneration) {
        if (generation != policyGeneration || closed) return
        _state.value = _state.value.copy(
            playUpdateAvailable = false,
            diagnostic = "Play update APIs unavailable",
        )
        if (requirement == UpdateRequirement.IMMEDIATE) {
            showRequired("required update is unavailable")
        }
    }

    private fun showRequired(diagnostic: String) {
        _state.value = _state.value.copy(
            gate = AppUpdateGate.REQUIRED,
            diagnostic = diagnostic,
        )
    }

    private fun applyFlexibleEvent(
        event: FlexibleUpdateEvent,
        diagnostic: String? = null,
    ): FlexibleUpdateTransition {
        val transition = transitionFlexibleUpdate(_state.value.flexibleUpdateState, event)
        if (transition.suppressPrompt) {
            cache.suppressFlexiblePrompt(System.currentTimeMillis())
        }
        _state.value = _state.value.copy(
            flexibleUpdateState = transition.state,
            diagnostic = diagnostic,
        )
        return transition
    }

    private fun handleInstallState(installState: InstallState) {
        if (closed || installFlowGeneration != policyGeneration) return
        when {
            flexibleUpdateReady(installState.installStatus()) -> {
                flexibleFlowStarted = false
                pendingFlexibleInfo = null
                applyFlexibleEvent(FlexibleUpdateEvent.DOWNLOAD_READY)
            }
            flexibleUpdateInProgress(installState.installStatus()) -> {
                pendingFlexibleInfo = null
                applyFlexibleEvent(FlexibleUpdateEvent.DOWNLOAD_STARTED)
            }
            installState.installStatus() == InstallStatus.INSTALLED -> {
                flexibleFlowStarted = false
                pendingFlexibleInfo = null
                applyFlexibleEvent(FlexibleUpdateEvent.INSTALLED)
            }
            installState.installStatus() == InstallStatus.FAILED ||
                installState.installStatus() == InstallStatus.CANCELED -> {
                flexibleFlowStarted = false
                pendingFlexibleInfo = null
                applyFlexibleEvent(FlexibleUpdateEvent.DOWNLOAD_FAILED)
            }
        }
    }

}
