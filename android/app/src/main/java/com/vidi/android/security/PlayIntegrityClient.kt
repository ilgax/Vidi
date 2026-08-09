package com.vidi.android.security

import android.content.Context
import android.util.Log
import com.google.android.gms.tasks.Task
import com.google.android.play.core.integrity.IntegrityManagerFactory
import com.google.android.play.core.integrity.StandardIntegrityManager
import com.vidi.android.BuildConfig
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.suspendCancellableCoroutine
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.coroutines.resume

/**
 * PlayIntegrityClient is the single Vidi surface for Google Play Integrity
 * (Standard API). It is deliberately non-fatal: every failure is converted to
 * a [PlayIntegrityResult.Unavailable] outcome so the rest of the app never
 * crashes, blocks application startup, or gates a check-in/DNS query.
 *
 * Responsibilities:
 *  - initialize the StandardIntegrityManager once per process
 *  - warm/prepare the token provider (via [warmUp])
 *  - re-prepare a fresh provider when the current one is invalidated
 *  - request an integrity token bound to the canonical request hash
 *  - expose a suspend-friendly API to the rest of Vidi
 *
 * The cloud project number comes from BuildConfig and is public metadata (not
 * a secret). When absent the client reports unavailable without touching
 * Google Play Services, so local debug/CI builds never require Play Integrity
 * configuration.
 */
class PlayIntegrityClient(private val context: Context) {

    private companion object {
        const val TAG = "PlayIntegrityClient"
    }

    @Volatile
    private var provider: StandardIntegrityManager.StandardIntegrityTokenProvider? = null

    /** Guards concurrent re-prepares so only one warm-up runs at a time. */
    private val preparing = AtomicBoolean(false)

    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)

    /** Cloud project number from BuildConfig; empty when unset. */
    private val cloudProjectNumber: String =
        BuildConfig.PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER.orEmpty()

    /** True when Play Integrity is configured on this build. */
    val isConfigured: Boolean
        get() = parsePlayIntegrityCloudProjectNumber(cloudProjectNumber) != null

    /**
     * Warms/prepares the token provider. Safe to call on application start;
     * never blocks startup; failures downgrade to a no-op (the next token
     * request re-prepares on demand).
     */
    fun warmUp() {
        if (!isConfigured) return
        if (preparing.compareAndSet(false, true)) {
            scope.launch {
                try {
                    prepareProvider()
                } catch (t: Throwable) {
                    Log.d(TAG, "warm-up failed: ${t.message}")
                } finally {
                    preparing.set(false)
                }
            }
        }
    }

    /**
     * Requests an integrity token for [requestHash] (hex-encoded SHA-256 of
     * the canonical request payload) and returns the opaque token string, or
     * [PlayIntegrityResult.Unavailable] when the device cannot attest.
     * Never throws.
     */
    suspend fun requestToken(requestHash: String): PlayIntegrityResult {
        if (!isConfigured) {
            return PlayIntegrityResult.Unavailable("cloud project number not configured")
        }

        if (provider == null && !prepareProviderIfNeeded()) {
            return PlayIntegrityResult.Unavailable("integrity provider unavailable")
        }
        val active = provider ?: return PlayIntegrityResult.Unavailable("integrity provider unavailable")

        return try {
            val req = StandardIntegrityManager.StandardIntegrityTokenRequest
                .builder()
                .setRequestHash(requestHash)
                .build()
            val token = active.request(req).await()?.token()
            if (token.isNullOrBlank()) {
                PlayIntegrityResult.Unavailable("empty integrity token")
            } else {
                PlayIntegrityResult.Token(token)
            }
        } catch (t: Throwable) {
            // The provider can expire; drop it so the next call re-prepares.
            provider = null
            PlayIntegrityResult.Unavailable(t.message ?: "token request failed")
        }
    }

    // ── Internals ─────────────────────────────────────────────────────────────

    private fun standardManager(): StandardIntegrityManager =
        IntegrityManagerFactory.createStandard(context)

    /**
     * Prepares a fresh token provider. Throws on failure; the caller decides
     * how to degrade. Google limits prepares to 5/minute; Vidi's hourly
     * cadence stays far below that.
     */
    private suspend fun prepareProvider() {
        val projectNumber = parsePlayIntegrityCloudProjectNumber(cloudProjectNumber)
            ?: throw IllegalStateException("invalid Play Integrity cloud project number")
        val manager = standardManager()
        val req = StandardIntegrityManager.PrepareIntegrityTokenRequest
            .builder()
            .setCloudProjectNumber(projectNumber)
            .build()
        provider = manager.prepareIntegrityToken(req).await()
    }

    private suspend fun prepareProviderIfNeeded(): Boolean {
        if (provider != null) return true
        return try {
            prepareProvider()
            provider != null
        } catch (t: Throwable) {
            Log.d(TAG, "re-prepare failed: ${t.message}")
            false
        }
    }
}

internal fun parsePlayIntegrityCloudProjectNumber(raw: String): Long? {
    val normalized = raw.trim()
    if (!normalized.matches(Regex("[0-9]+"))) return null
    return normalized.toLongOrNull()?.takeIf { it > 0 }
}

/**
 * Result of a Play Integrity token request. Vidi never treats a failure as
 * fatal; the server decides whether a verdict is trustworthy.
 */
sealed class PlayIntegrityResult {
    data class Token(val token: String) : PlayIntegrityResult()
    data class Unavailable(val reason: String) : PlayIntegrityResult()
}

/**
 * Suspends a Play tasks API Task into a coroutine, returning null on
 * failure/cancellation so callers never see Google Play exceptions.
 */
internal suspend fun <T> Task<T>.await(): T? = suspendCancellableCoroutine { cont ->
    addOnSuccessListener { value -> if (cont.isActive) cont.resume(value) }
    addOnFailureListener { error ->
        Log.d("PlayIntegrityClient", "task failed: ${error.message}")
        if (cont.isActive) cont.resume(null)
    }
    cont.invokeOnCancellation { /* listeners are ignored once the coroutine dies */ }
}
