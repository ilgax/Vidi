package com.vidi.android.update

import com.google.android.play.core.install.model.InstallStatus
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AppUpdateCoordinatorDecisionTest {
    @Test
    fun flexibleUpdateShowsAppOwnedPromptOnlyWhenPlayAllowsIt() {
        assertEquals(
            PlayUpdateAction.SHOW_FLEXIBLE_PROMPT,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.FLEXIBLE,
                updateAvailable = true,
                immediateInProgress = false,
                flexibleAllowed = true,
                immediateAllowed = false,
            ),
        )
        assertEquals(
            PlayUpdateAction.NONE,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.FLEXIBLE,
                updateAvailable = true,
                immediateInProgress = false,
                flexibleAllowed = false,
                immediateAllowed = false,
            ),
        )
    }

    @Test
    fun flexiblePromptDoesNotRepeatWhileItIsVisibleOrTheUpdateIsActive() {
        listOf(
            FlexibleUpdateState.PROMPT_AVAILABLE,
            FlexibleUpdateState.DOWNLOADING,
            FlexibleUpdateState.READY_TO_INSTALL,
        ).forEach { flexibleUpdateState ->
            assertEquals(
                PlayUpdateAction.NONE,
                decidePlayUpdateAction(
                    requirement = UpdateRequirement.FLEXIBLE,
                    updateAvailable = true,
                    immediateInProgress = false,
                    flexibleAllowed = true,
                    immediateAllowed = false,
                    flexibleUpdateState = flexibleUpdateState,
                ),
            )
        }
        assertEquals(
            PlayUpdateAction.NONE,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.FLEXIBLE,
                updateAvailable = true,
                immediateInProgress = false,
                flexibleAllowed = true,
                immediateAllowed = false,
                flexibleFlowActive = true,
            ),
        )
    }

    @Test
    fun acceptingOrDismissingFlexiblePromptHasDeterministicEffects() {
        val accepted = transitionFlexibleUpdate(
            FlexibleUpdateState.PROMPT_AVAILABLE,
            FlexibleUpdateEvent.USER_ACCEPTED,
        )
        assertEquals(FlexibleUpdateState.DOWNLOADING, accepted.state)
        assertTrue(accepted.startPlayFlow)
        assertEquals(false, accepted.suppressPrompt)

        val dismissed = transitionFlexibleUpdate(
            FlexibleUpdateState.PROMPT_AVAILABLE,
            FlexibleUpdateEvent.USER_DISMISSED,
        )
        assertEquals(FlexibleUpdateState.IDLE, dismissed.state)
        assertEquals(false, dismissed.startPlayFlow)
        assertTrue(dismissed.suppressPrompt)
    }

    @Test
    fun immediateUpdateStartsOrResumesOnlyWhenAllowed() {
        assertEquals(
            PlayUpdateAction.START_IMMEDIATE,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.IMMEDIATE,
                updateAvailable = true,
                immediateInProgress = false,
                flexibleAllowed = false,
                immediateAllowed = true,
            ),
        )
        assertEquals(
            PlayUpdateAction.RESUME_IMMEDIATE,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.IMMEDIATE,
                updateAvailable = false,
                immediateInProgress = true,
                flexibleAllowed = false,
                immediateAllowed = true,
            ),
        )
        assertEquals(
            PlayUpdateAction.SHOW_REQUIRED,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.IMMEDIATE,
                updateAvailable = true,
                immediateInProgress = false,
                flexibleAllowed = false,
                immediateAllowed = false,
            ),
        )
    }

    @Test
    fun sideLoadedAndCanceledRequiredUpdatesRemainGated() {
        assertEquals(
            PlayUpdateAction.SHOW_REQUIRED,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.IMMEDIATE,
                updateAvailable = false,
                immediateInProgress = false,
                flexibleAllowed = false,
                immediateAllowed = false,
            ),
        )
    }

    @Test
    fun flexibleDownloadCompletionIsRecognized() {
        assertTrue(com.vidi.android.update.flexibleUpdateReady(InstallStatus.DOWNLOADED))
        assertEquals(
            FlexibleUpdateState.READY_TO_INSTALL,
            transitionFlexibleUpdate(
                FlexibleUpdateState.DOWNLOADING,
                FlexibleUpdateEvent.DOWNLOAD_READY,
            ).state,
        )
    }

    @Test
    fun flexibleCancellationReturnsToOpenStateWithoutCreatingRequiredGate() {
        val canceled = transitionFlexibleUpdate(
            FlexibleUpdateState.DOWNLOADING,
            FlexibleUpdateEvent.PLAY_FLOW_CANCELED,
        )
        assertEquals(FlexibleUpdateState.IDLE, canceled.state)
        assertTrue(canceled.suppressPrompt)
        assertEquals(
            AppUpdateGate.OPEN,
            AppUpdateUiState(flexibleUpdateState = canceled.state).gate,
        )
    }

    @Test
    fun flexibleSuppressionBlocksOnlyAutomaticFlexibleLaunch() {
        assertEquals(
            PlayUpdateAction.NONE,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.FLEXIBLE,
                updateAvailable = true,
                immediateInProgress = false,
                flexibleAllowed = true,
                immediateAllowed = true,
                flexiblePromptSuppressed = true,
            ),
        )
        assertEquals(
            PlayUpdateAction.START_IMMEDIATE,
            decidePlayUpdateAction(
                requirement = UpdateRequirement.IMMEDIATE,
                updateAvailable = true,
                immediateInProgress = false,
                flexibleAllowed = true,
                immediateAllowed = true,
                flexiblePromptSuppressed = true,
            ),
        )
    }
}
