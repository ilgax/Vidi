package com.vidi.android.update

import com.google.android.play.core.install.model.InstallStatus
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class AppUpdateCoordinatorDecisionTest {
    @Test
    fun flexibleUpdateStartsOnlyWhenPlayAllowsIt() {
        assertEquals(
            PlayUpdateAction.START_FLEXIBLE,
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
