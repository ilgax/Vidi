package com.vidi.android.update

import android.app.Activity
import com.google.android.play.core.install.model.ActivityResult as PlayActivityResult
import com.vidi.android.data.api.UpdatePolicyBody
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.async
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.yield
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class AppUpdatePolicyTest {
    @Test
    fun updatePolicyRequiresAnEnrolledDeviceIdentity() {
        assertFalse(hasEnrolledDeviceIdentity(null))
        assertFalse(hasEnrolledDeviceIdentity(""))
        assertFalse(hasEnrolledDeviceIdentity("   "))
        assertTrue(hasEnrolledDeviceIdentity("device-id"))
    }

    @Test
    fun currentVersionAtLatestDoesNotPrompt() {
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1026, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionAboveLatestDoesNotPrompt() {
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1027, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionBetweenMinimumAndLatestUsesFlexibleUpdate() {
        assertEquals(
            UpdateRequirement.FLEXIBLE,
            decideUpdateRequirement(1025, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionBelowMinimumUsesImmediateUpdate() {
        assertEquals(
            UpdateRequirement.IMMEDIATE,
            decideUpdateRequirement(1024, latestVersionCode = 1026, minimumVersionCode = 1025),
        )
    }

    @Test
    fun currentVersionEqualToMinimumIsFlexibleWhenLatestIsHigher() {
        assertEquals(
            UpdateRequirement.FLEXIBLE,
            decideUpdateRequirement(1025, latestVersionCode = 1027, minimumVersionCode = 1025),
        )
    }

    @Test
    fun equalMinimumAndLatestIsDeterministic() {
        assertEquals(
            UpdateRequirement.IMMEDIATE,
            decideUpdateRequirement(1024, latestVersionCode = 1025, minimumVersionCode = 1025),
        )
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1025, latestVersionCode = 1025, minimumVersionCode = 1025),
        )
    }

    @Test
    fun invalidServerPolicyIsSafeNoOp() {
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1, latestVersionCode = 10, minimumVersionCode = 11),
        )
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1, latestVersionCode = -1, minimumVersionCode = 0),
        )
        assertEquals(
            UpdateRequirement.NONE,
            decideUpdateRequirement(1, latestVersionCode = null, minimumVersionCode = null),
        )
        assertFalse(AppUpdatePolicy(10, 11).isValid())
        assertTrue(AppUpdatePolicy(10, 10).isValid())
    }

    @Test
    fun flexibleCancellationSuppressionExpiresAfterTwelveHours() {
        val canceledAt = 1_000L
        val suppressedUntil = flexiblePromptSuppressionUntil(canceledAt)

        assertTrue(isFlexiblePromptSuppressed(canceledAt + 1, suppressedUntil))
        assertTrue(
            isFlexiblePromptSuppressed(
                canceledAt + FLEXIBLE_PROMPT_SUPPRESSION_MS - 1,
                suppressedUntil,
            ),
        )
        assertFalse(isFlexiblePromptSuppressed(suppressedUntil, suppressedUntil))
    }

    @Test
    fun flexibleCancellationSuppressesAutomaticPrompt() {
        assertTrue(shouldSuppressFlexiblePromptAfterResult(Activity.RESULT_CANCELED))
    }

    @Test
    fun flexiblePlayFailureSuppressesAutomaticPrompt() {
        assertTrue(
            shouldSuppressFlexiblePromptAfterResult(
                PlayActivityResult.RESULT_IN_APP_UPDATE_FAILED,
            ),
        )
    }

    @Test
    fun successfulFlexibleResultDoesNotSuppressAutomaticPrompt() {
        assertFalse(shouldSuppressFlexiblePromptAfterResult(Activity.RESULT_OK))
    }

    @Test
    fun policyRefreshIsDueOnlyAfterFifteenMinutesAndNotWhileInFlight() {
        val firstAttempt = 10_000L
        assertTrue(shouldRefreshUpdatePolicy(firstAttempt, null))
        assertFalse(
            shouldRefreshUpdatePolicy(
                firstAttempt + UPDATE_POLICY_REFRESH_INTERVAL_MS - 1,
                firstAttempt,
            ),
        )
        assertTrue(
            shouldRefreshUpdatePolicy(
                firstAttempt + UPDATE_POLICY_REFRESH_INTERVAL_MS,
                firstAttempt,
            ),
        )
        assertFalse(
            shouldRefreshUpdatePolicy(
                firstAttempt + UPDATE_POLICY_REFRESH_INTERVAL_MS,
                firstAttempt,
                requestInFlight = true,
            ),
        )
    }

    @Test
    fun policyResolutionReplacesValidCacheClearsDisabledAndRetainsMalformed() {
        val cached = AppUpdatePolicy(latestVersionCode = 20, minimumVersionCode = 18)
        val replacement = resolveUpdatePolicyResponse(
            UpdatePolicyBody(latest_version_code = 30, minimum_version_code = 25),
            cached,
        )
        assertEquals(UpdatePolicyResponseKind.VALID, replacement.kind)
        assertEquals(AppUpdatePolicy(30, 25), replacement.policy)

        val disabled = resolveUpdatePolicyResponse(null, cached)
        assertEquals(UpdatePolicyResponseKind.DISABLED, disabled.kind)
        assertEquals(null, disabled.policy)

        val malformed = resolveUpdatePolicyResponse(
            UpdatePolicyBody(latest_version_code = 17, minimum_version_code = 19),
            cached,
        )
        assertEquals(UpdatePolicyResponseKind.MALFORMED, malformed.kind)
        assertEquals(cached, malformed.policy)
    }

    @Test
    fun concurrentRefreshCallersCoalesceWithinTheSerializedRefreshLock() = runBlocking {
        val lock = UpdatePolicyRefreshLock()
        val nowMillis = 1_000L
        var lastAttemptMillis: Long? = null
        var networkRequests = 0
        val firstRefreshStarted = CompletableDeferred<Unit>()
        val releaseFirstRefresh = CompletableDeferred<Unit>()

        suspend fun refreshCaller(): Boolean = lock.withLock {
            if (!shouldRefreshUpdatePolicy(nowMillis, lastAttemptMillis)) {
                return@withLock false
            }
            lastAttemptMillis = nowMillis
            networkRequests += 1
            if (networkRequests == 1) {
                firstRefreshStarted.complete(Unit)
                releaseFirstRefresh.await()
            }
            true
        }

        val first = async(start = CoroutineStart.LAZY) { refreshCaller() }
        val second = async(start = CoroutineStart.LAZY) { refreshCaller() }
        first.start()
        firstRefreshStarted.await()
        second.start()
        yield()
        releaseFirstRefresh.complete(Unit)

        assertTrue(first.await())
        assertFalse(second.await())
        assertEquals(1, networkRequests)
    }

    @Test
    fun canceledPolicyRequestDoesNotConsumeRefreshCooldown() {
        val nowMillis = 2_000L
        var lastAttemptMillis: Long? = null
        val runner = UpdatePolicyRequestRunner { lastAttemptMillis = it }
        var cancellationEscaped = false

        try {
            runBlocking {
                runner.execute(nowMillis) {
                    throw CancellationException("coordinator stopped")
                }
            }
        } catch (_: CancellationException) {
            cancellationEscaped = true
        }

        assertTrue(cancellationEscaped)
        assertEquals(null, lastAttemptMillis)
        assertTrue(shouldRefreshUpdatePolicy(nowMillis, lastAttemptMillis))
    }
}
