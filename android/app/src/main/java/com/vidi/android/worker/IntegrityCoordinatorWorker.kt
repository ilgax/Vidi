package com.vidi.android.worker

import android.content.Context
import androidx.work.BackoffPolicy
import androidx.work.CoroutineWorker
import androidx.work.Constraints
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.ExistingWorkPolicy
import androidx.work.NetworkType
import androidx.work.OneTimeWorkRequestBuilder
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import androidx.work.WorkerParameters
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.IntegrityChallengeResponse
import com.vidi.android.data.api.IntegrityVerifyRequest
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.security.PlayIntegrityClient
import com.vidi.android.security.PlayIntegrityRequestHash
import com.vidi.android.security.PlayIntegrityResult
import kotlinx.coroutines.flow.first
import java.util.concurrent.TimeUnit
import kotlin.random.Random

/**
 * Pure decision logic for the integrity worker's network outcome, extracted
 * so JVM unit tests can exercise failure behavior without Android classes.
 */
internal enum class IntegrityWorkDecision {
    SUCCESS,
    RETRY,
    PERMANENT,
}

internal object IntegrityWorkPolicy {
    fun decideForResponse(code: Int?): IntegrityWorkDecision = when {
        code == null -> IntegrityWorkDecision.RETRY
        code in 200..299 -> IntegrityWorkDecision.SUCCESS
        code == 409 -> IntegrityWorkDecision.SUCCESS // challenge consumed (replay/dup) — done
        code == 503 -> IntegrityWorkDecision.RETRY // core not configured — try later
        code in 400..499 -> IntegrityWorkDecision.PERMANENT
        else -> IntegrityWorkDecision.RETRY
    }
}

/**
 * Binds an integrity token to the canonical device UUID authenticated by Core
 * when it issued the challenge. The stored v1 signed device credential is
 * deliberately opaque authentication data and must never be hashed here.
 */
internal object IntegrityRequestBinding {
    fun computeRequestHash(challengeResponse: IntegrityChallengeResponse): String? {
        if (challengeResponse.challenge.isBlank() || challengeResponse.device_id.isBlank()) {
            return null
        }
        return PlayIntegrityRequestHash.compute(
            challengeResponse.device_id,
            challengeResponse.challenge,
        )
    }
}

/**
 * IntegrityCoordinator runs the server-verified Play Integrity flow
 * independently of the 15-minute heartbeat:
 *
 *  1. fetch a fresh one-time challenge and authenticated canonical UUID from Core
 *  2. compute the canonical request hash (device + challenge)
 *  3. request a Standard Play Integrity token bound to that hash
 *  4. submit the opaque token + challenge to Core, which decodes and verifies
 *
 * All failures are telemetry: IntegrityCoordinator never blocks check-ins,
 * VPN, DNS, enrollment, or dev mode. The server decides trustworthiness.
 */
class IntegrityCoordinatorWorker(
    appContext: Context,
    workerParams: WorkerParameters,
) : CoroutineWorker(appContext, workerParams) {

    private val deviceStore by lazy { DeviceStore(applicationContext) }
    private val integrityClient by lazy { PlayIntegrityClient(applicationContext) }

    override suspend fun doWork(): Result {
        if (!integrityClient.isConfigured) {
            // Local debug / CI without Play Integrity config: nothing to do.
            return Result.success()
        }
        val deviceId = deviceStore.deviceIdFlow.first()
        if (deviceId.isNullOrBlank()) {
            return Result.failure()
        }
        ApiClient.updateDeviceId(deviceId)

        val challengeResponse = runCatching {
            ApiClient.api.getIntegrityChallenge().body()?.data
        }.getOrNull() ?: return Result.retry()
        val challenge = challengeResponse.challenge
        val requestHash = IntegrityRequestBinding.computeRequestHash(challengeResponse)
            ?: return Result.retry()
        val tokenResult = integrityClient.requestToken(requestHash)
        val token = (tokenResult as? PlayIntegrityResult.Token)?.token
            ?: return Result.retry() // unavailable or failed; try next periodic run

        val verifyResponse = runCatching {
            ApiClient.api.submitIntegrityVerification(
                IntegrityVerifyRequest(
                    challenge = challenge,
                    integrity_token = token,
                ),
            )
        }.getOrNull()

        return when (IntegrityWorkPolicy.decideForResponse(verifyResponse?.code())) {
            IntegrityWorkDecision.SUCCESS -> Result.success()
            IntegrityWorkDecision.PERMANENT -> Result.success() // stop retrying permanent errors
            IntegrityWorkDecision.RETRY -> Result.retry()
        }
    }

    companion object {
        const val PERIODIC_WORK_NAME = "integrity_coordinator"
        const val IMMEDIATE_WORK_NAME = "integrity_coordinator_immediate"

        // A few hours between integrity attestations: frequent enough to be a
        // meaningful security signal, rare enough to stay far below Play quota.
        const val PERIODIC_INTERVAL_HOURS = 6L

        /** Enqueues the unique periodic integrity job (idempotent). */
        fun schedule(context: Context) {
            val request = PeriodicWorkRequestBuilder<IntegrityCoordinatorWorker>(
                PERIODIC_INTERVAL_HOURS,
                TimeUnit.HOURS,
            )
                .setConstraints(
                    Constraints.Builder()
                        .setRequiredNetworkType(NetworkType.CONNECTED)
                        .build(),
                )
                .build()
            WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                PERIODIC_WORK_NAME,
                ExistingPeriodicWorkPolicy.UPDATE,
                request,
            )
        }

        /**
         * Enqueues an immediate integrity check (enrollment completion, app
         * start when enrolled, or when the app decides a refresh is needed).
         * Uses a unique name so duplicate triggers collapse into one job.
         */
        fun checkNow(context: Context) {
            val request = OneTimeWorkRequestBuilder<IntegrityCoordinatorWorker>()
                .setConstraints(
                    Constraints.Builder()
                        .setRequiredNetworkType(NetworkType.CONNECTED)
                        .build(),
                )
                .setBackoffCriteria(BackoffPolicy.EXPONENTIAL, 15, TimeUnit.MINUTES)
                .addTag(PERIODIC_WORK_NAME)
                .build()
            WorkManager.getInstance(context).enqueueUniqueWork(
                IMMEDIATE_WORK_NAME,
                ExistingWorkPolicy.KEEP,
                request,
            )
        }

        /** Random jitter is unnecessary; WorkManager already offsets periods. */
        @Suppress("unused")
        private fun jitterMs(): Long = Random.nextLong(0, 15 * 60_000L)
    }
}
