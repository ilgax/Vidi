package com.vidi.android.data.local

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.longPreferencesKey
import androidx.datastore.preferences.core.MutablePreferences
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import com.vidi.android.data.api.AppBlockAttempt
import com.vidi.android.data.api.AppBlockPolicy
import com.vidi.android.data.api.LocalLockAuthorization
import com.vidi.android.data.api.LocalLockOverrideEvent
import com.vidi.android.worker.LocalOverrideLease
import com.vidi.android.worker.AppBlockQuotaStore
import com.vidi.android.worker.TrustedPolicyClock
import com.vidi.android.worker.SecureLockMarkerStore
import com.vidi.android.worker.recoverSecureLockState
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json
import java.time.Instant

val Context.dataStore: DataStore<Preferences> by preferencesDataStore(name = "device_prefs")

internal object ScreenTimeCompletionLedger {
    const val MAX_IDS = 64

    fun decode(value: String?): List<String> = value
        .orEmpty()
        .lineSequence()
        .filter(String::isNotBlank)
        .distinct()
        .toList()
        .takeLast(MAX_IDS)

    fun contains(completedIds: List<String>, requestId: String): Boolean = requestId in completedIds

    fun mark(completedIds: List<String>, requestId: String): List<String> =
        (completedIds.filterNot { it == requestId } + requestId).takeLast(MAX_IDS)

    fun encode(completedIds: List<String>): String = completedIds.joinToString("\n")
}

internal object AppBlockAttemptLedger {
    const val MAX_ATTEMPTS = 256
    const val MAX_UPLOAD_ATTEMPTS = 10
    const val DEDUP_WINDOW_MS = 5 * 60 * 1000L

    private val json = Json { ignoreUnknownKeys = true }

    fun decode(value: String?): List<AppBlockAttempt> = runCatching {
        json.decodeFromString<List<AppBlockAttempt>>(value.orEmpty())
    }.getOrDefault(emptyList()).takeLast(MAX_ATTEMPTS)

    fun encode(attempts: List<AppBlockAttempt>): String = json.encodeToString(attempts.takeLast(MAX_ATTEMPTS))

    fun append(
        attempts: List<AppBlockAttempt>,
        attempt: AppBlockAttempt,
    ): List<AppBlockAttempt> {
        val attemptedAt = runCatching { java.time.Instant.parse(attempt.attempted_at) }.getOrNull()
            ?: return attempts.takeLast(MAX_ATTEMPTS)
        val duplicate = attempts.any { existing ->
            existing.package_name == attempt.package_name &&
                existing.reason == attempt.reason &&
                runCatching { java.time.Duration.between(java.time.Instant.parse(existing.attempted_at), attemptedAt).abs().toMillis() }
                    .getOrNull()
                    ?.let { it <= DEDUP_WINDOW_MS } == true
        }
        if (duplicate || attempts.any { it.client_event_id == attempt.client_event_id }) {
            return attempts.takeLast(MAX_ATTEMPTS)
        }
        return (attempts + attempt).takeLast(MAX_ATTEMPTS)
    }

    fun acknowledge(attempts: List<AppBlockAttempt>, committedIds: Set<String>): List<AppBlockAttempt> =
        attempts.filterNot { it.client_event_id in committedIds }
}

internal data class StoredLockState(
    val revision: Long = 0L,
    val lockedUntil: String? = null,
    val message: String? = null,
    val imageUrl: String? = null,
    val overrideRevision: Long? = null,
) {
    val effectiveLocked: Boolean get() = lockedUntil != null && overrideRevision != revision
}

/**
 * Non-secret enrollment generation bound to the signed device credential.
 * Generation changes on every enrollment so telemetry captured under one
 * enrollment can never be uploaded under a later one, even when the signed
 * token payload is reused by a reactivated device row.
 */
data class EnrollmentIdentity(
    val token: String,
    val generation: String,
)

/**
 * Local revision sentinel after authoritative unenrollment. It is below every
 * server revision (including 0), so the next enrollment's first lock/unlock is
 * accepted even when the server starts its new revision domain at 0.
 */
internal const val UNENROLLED_LOCK_REVISION = -1L

internal enum class LockStateUpdateStatus {
    APPLIED,
    STALE,
    UNCHANGED,
}

internal data class LockStateUpdateResult(
    val status: LockStateUpdateStatus,
    val state: StoredLockState,
) {
    val applied: Boolean
        get() = status == LockStateUpdateStatus.APPLIED
}

class DeviceStore internal constructor(
    private val dataStore: DataStore<Preferences>,
    private val appContext: Context? = null,
    private val secureLockMarker: com.vidi.android.worker.SecureLockMarkerPersistence? = appContext?.let(::SecureLockMarkerStore),
) {
    constructor(context: Context) : this(context.dataStore, context.applicationContext)

    private val defaultUserSwitchClock: UserSwitchClock by lazy {
        appContext?.let(::AndroidUserSwitchClock) ?: ProcessStableUserSwitchClock
    }

    internal fun userSwitchRecorder(
        clock: UserSwitchClock = defaultUserSwitchClock,
    ): UserSwitchRecorder = UserSwitchRecorder(dataStore, clock)

    companion object {
        val DEVICE_ID = stringPreferencesKey("device_id")
        val ENROLLMENT_GENERATION = stringPreferencesKey("enrollment_generation")
        val DNS_STATUS = stringPreferencesKey("dns_status")
        val PUSH_TOKEN = stringPreferencesKey("push_token")
        val LOCKED_UNTIL = stringPreferencesKey("locked_until")
        val LOCK_IMAGE_URL = stringPreferencesKey("lock_image_url")
        val LOCK_MESSAGE = stringPreferencesKey("lock_message")
        val LOCK_REVISION = longPreferencesKey("lock_revision")
        val DEV_SETTINGS_REVISION = androidx.datastore.preferences.core.longPreferencesKey("dev_settings_revision")
        internal val LOCAL_LOCK_AUTHORIZATION = stringPreferencesKey("local_lock_authorization")
        internal val LOCAL_OVERRIDE_REVISION = longPreferencesKey("local_override_revision")
        internal val LOCAL_OVERRIDE_BINDING = stringPreferencesKey("local_override_binding")
        internal val LOCAL_OVERRIDE_PENDING_EVENT = stringPreferencesKey("local_override_pending_event")
        internal val LOCAL_OVERRIDE_EVENTS = stringPreferencesKey("local_override_events")
        val DEV_MODE = booleanPreferencesKey("dev_mode")
        val DEV_PORTAL_BLOCKED = booleanPreferencesKey("dev_portal_blocked")
        val BYPASS_BLOCKING = booleanPreferencesKey("bypass_blocking")
        val STEALTH_MODE = booleanPreferencesKey("stealth_mode")
        val FULL_TUNNEL = booleanPreferencesKey("full_tunnel")
        val HIDDEN_SCREEN_TIME_PACKAGES = stringPreferencesKey("hidden_screen_time_packages")
        val COMPLETED_SCREEN_TIME_REQUESTS =
            stringPreferencesKey("completed_screen_time_requests")
        val APP_BLOCK_POLICY = stringPreferencesKey("app_block_policy")
        val APP_BLOCK_ATTEMPTS = stringPreferencesKey("app_block_attempts")
        internal val APP_BLOCK_QUOTA_USAGE = stringPreferencesKey("app_block_quota_usage")
        val HOME_IMAGE_URL = stringPreferencesKey("branding_home_image_url")
        val APP_BLOCK_IMAGE_URL = stringPreferencesKey("branding_app_block_image_url")
        val TRUSTED_SERVER_TIME = stringPreferencesKey("trusted_server_time")
        val TRUSTED_ANCHOR_ELAPSED = longPreferencesKey("trusted_anchor_elapsed_ms")
        val TRUSTED_ANCHOR_BOOT_ID = longPreferencesKey("trusted_anchor_boot_id")
    }

    val deviceIdFlow: Flow<String?> = dataStore.data.map { it[DEVICE_ID] }
    val enrollmentIdentityFlow: Flow<EnrollmentIdentity?> = dataStore.data.map { prefs ->
        val token = prefs[DEVICE_ID]
        val generation = prefs[ENROLLMENT_GENERATION]
        if (token.isNullOrEmpty() || generation.isNullOrEmpty()) {
            null
        } else {
            EnrollmentIdentity(token, generation)
        }
    }
    val dnsStatusFlow: Flow<String?> = dataStore.data.map { it[DNS_STATUS] }
    val pushTokenFlow: Flow<String?> = dataStore.data.map { it[PUSH_TOKEN] }
    val lockedUntilFlow: Flow<String?> = dataStore.data.map { it[LOCKED_UNTIL] }
    val lockImageUrlFlow: Flow<String?> = dataStore.data.map { it[LOCK_IMAGE_URL] }
    val lockMessageFlow: Flow<String?> = dataStore.data.map { it[LOCK_MESSAGE] }
    val lockRevisionFlow: Flow<Long> = dataStore.data.map { it[LOCK_REVISION] ?: 0L }
    internal val lockStateFlow: Flow<StoredLockState> = dataStore.data.map(::readLockState)
    val homeImageUrlFlow: Flow<String?> = dataStore.data.map { it[HOME_IMAGE_URL] }
    val appBlockImageUrlFlow: Flow<String?> = dataStore.data.map { it[APP_BLOCK_IMAGE_URL] }
    val devModeFlow: Flow<Boolean> = dataStore.data.map { it[DEV_MODE] ?: false }
    val devPortalBlockedFlow: Flow<Boolean> =
        dataStore.data.map { it[DEV_PORTAL_BLOCKED] ?: false }
    val bypassBlockingFlow: Flow<Boolean> =
        dataStore.data.map { it[BYPASS_BLOCKING] ?: false }
    val stealthModeFlow: Flow<Boolean> = dataStore.data.map { it[STEALTH_MODE] ?: false }
    val fullTunnelFlow: Flow<Boolean> = dataStore.data.map { it[FULL_TUNNEL] ?: false }
    val hiddenScreenTimePackagesFlow: Flow<Set<String>> = dataStore.data.map { preferences ->
        ScreenTimeCompletionLedger.decode(preferences[HIDDEN_SCREEN_TIME_PACKAGES]).toSet()
    }
    val completedScreenTimeRequestsFlow: Flow<List<String>> =
        dataStore.data.map { preferences ->
            ScreenTimeCompletionLedger.decode(preferences[COMPLETED_SCREEN_TIME_REQUESTS])
        }
    val appBlockPolicyFlow: Flow<AppBlockPolicy?> = dataStore.data.map { preferences ->
        preferences[APP_BLOCK_POLICY]?.let { value ->
            runCatching {
                Json { ignoreUnknownKeys = true }.decodeFromString<AppBlockPolicy>(value)
            }.getOrNull()
        }
    }
    internal val appBlockAttemptsFlow: Flow<List<AppBlockAttempt>> =
        dataStore.data.map { preferences -> AppBlockAttemptLedger.decode(preferences[APP_BLOCK_ATTEMPTS]) }

    suspend fun saveDeviceData(deviceId: String, generation: String?) {
        dataStore.edit { prefs ->
            if (prefs[DEVICE_ID] != deviceId) {
                prefs.remove(DEV_SETTINGS_REVISION)
                prefs[DEV_MODE] = false
                prefs[BYPASS_BLOCKING] = false
                prefs[STEALTH_MODE] = false
                prefs.remove(HIDDEN_SCREEN_TIME_PACKAGES)
            }
            if (prefs[DEVICE_ID] != deviceId || prefs[ENROLLMENT_GENERATION] != generation) {
                invalidateLocalOverride(prefs)
            }
            prefs[DEVICE_ID] = deviceId
            // The server is the sole source of the enrollment instance
            // identifier. Never invent one locally.
            if (generation.isNullOrEmpty()) {
                prefs.remove(ENROLLMENT_GENERATION)
            } else {
                prefs[ENROLLMENT_GENERATION] = generation
            }
            prefs[DNS_STATUS] = "unknown"
        }
    }

    /**
     * Persists the server-provided enrollment generation learned from an
     * authenticated heartbeat, so an already-enrolled device upgraded to this
     * build can bind Media Activity without re-enrolling. Ignored when the
     * device has no token.
     */
    suspend fun saveEnrollmentGeneration(generation: String) {
        if (generation.isEmpty()) return
        dataStore.edit { prefs ->
            if (!prefs[DEVICE_ID].isNullOrEmpty()) {
                if (prefs[ENROLLMENT_GENERATION] != generation) invalidateLocalOverride(prefs)
                prefs[ENROLLMENT_GENERATION] = generation
            }
        }
    }

    /**
     * Current enrollment identity (signed device token + server enrollment
     * generation). Returns null when either is missing: media activity is then
     * not recordable or uploadable.
     */
    suspend fun enrollmentIdentity(): EnrollmentIdentity? {
        val prefs = dataStore.data.first()
        val token = prefs[DEVICE_ID]
        val generation = prefs[ENROLLMENT_GENERATION]
        if (token.isNullOrEmpty() || generation.isNullOrEmpty()) return null
        return EnrollmentIdentity(token, generation)
    }

    suspend fun saveDnsStatus(status: String) {
        dataStore.edit { prefs ->
            prefs[DNS_STATUS] = status
        }
    }

    internal suspend fun saveTrustedTimeAnchor(anchor: TrustedPolicyClock.Anchor) {
        dataStore.edit { prefs ->
            prefs[TRUSTED_SERVER_TIME] = anchor.serverTime.toString()
            prefs[TRUSTED_ANCHOR_ELAPSED] = anchor.elapsedRealtimeMillis
            prefs[TRUSTED_ANCHOR_BOOT_ID] = anchor.bootId
        }
    }

    suspend fun savePushToken(token: String) {
        dataStore.edit { prefs ->
            prefs[PUSH_TOKEN] = token
        }
    }

    internal suspend fun trustedTimeAnchor(): TrustedPolicyClock.Anchor? {
        val prefs = dataStore.data.first()
        val serverTime = prefs[TRUSTED_SERVER_TIME]?.let { raw ->
            runCatching { Instant.parse(raw) }.getOrNull()
        } ?: return null
        val anchorElapsed = prefs[TRUSTED_ANCHOR_ELAPSED] ?: return null
        return TrustedPolicyClock.Anchor(
            serverTime = serverTime,
            elapsedRealtimeMillis = anchorElapsed,
            bootId = prefs[TRUSTED_ANCHOR_BOOT_ID] ?: 0L,
        )
    }

    internal suspend fun applyLockState(
        state: StoredLockState,
        allowEqualRevision: Boolean,
    ): LockStateUpdateResult {
        var result: LockStateUpdateResult? = null
        dataStore.edit { prefs ->
            val current = readLockState(prefs)
            when {
                state.revision < current.revision -> {
                    result = LockStateUpdateResult(LockStateUpdateStatus.STALE, current)
                }
                state.revision == current.revision && (!allowEqualRevision ||
                    (state.lockedUntil != null) != (current.lockedUntil != null)) -> {
                    result = LockStateUpdateResult(LockStateUpdateStatus.UNCHANGED, current)
                }
                state.revision == current.revision && state == current.copy(overrideRevision = null) -> {
                    result = LockStateUpdateResult(LockStateUpdateStatus.UNCHANGED, current)
                }
                else -> {
                    // Commit the minimal Direct Boot intent first. If the credential
                    // store write is interrupted, readLockState recovers this revision.
                    secureLockMarker?.commit(state)
                    writeLockState(prefs, state)
                    result = LockStateUpdateResult(LockStateUpdateStatus.APPLIED, readLockState(prefs))
                }
            }
        }
        return requireNotNull(result)
    }

    suspend fun saveLockState(
        until: String,
        imageUrl: String? = null,
        message: String? = null,
        revision: Long = 0L,
    ) {
        applyLockState(
            state = StoredLockState(
                revision = revision,
                lockedUntil = until,
                message = message,
                imageUrl = imageUrl,
            ),
            allowEqualRevision = true,
        )
    }

    val devSettingsRevisionFlow: Flow<Long> = dataStore.data.map { it[DEV_SETTINGS_REVISION] ?: 0L }

    suspend fun readDevSettings(): com.vidi.android.data.api.DevSettings {
        val prefs = dataStore.data.first()
        return com.vidi.android.data.api.DevSettings(
            prefs[DEV_MODE] ?: false, prefs[BYPASS_BLOCKING] ?: false,
            prefs[STEALTH_MODE] ?: false,
            ScreenTimeCompletionLedger.decode(prefs[HIDDEN_SCREEN_TIME_PACKAGES]).distinct().sorted(),
        )
    }

    suspend fun applyDevSettings(revision: Long, settings: com.vidi.android.data.api.DevSettings, expectedDevice: String? = null) {
        dataStore.edit { prefs ->
            require(expectedDevice == null || prefs[DEVICE_ID] == expectedDevice)
            require(revision > 0 && revision >= (prefs[DEV_SETTINGS_REVISION] ?: 0L))
            prefs[DEV_MODE] = settings.dev_mode
            prefs[BYPASS_BLOCKING] = settings.bypass_blocking
            prefs[STEALTH_MODE] = settings.stealth_mode
            prefs[HIDDEN_SCREEN_TIME_PACKAGES] = ScreenTimeCompletionLedger.encode(settings.hidden_packages.distinct().sorted())
            prefs[DEV_SETTINGS_REVISION] = revision
        }
    }

    suspend fun saveDevMode(enabled: Boolean) {
        dataStore.edit { prefs ->
            prefs[DEV_MODE] = enabled
        }
    }

    /** Stores the teacher's images; a cleared image restores the bundled artwork. */
    suspend fun saveBranding(branding: com.vidi.android.data.api.TeacherBranding) {
        dataStore.edit { prefs ->
            for ((key, raw) in listOf(
                HOME_IMAGE_URL to branding.home_image_url,
                APP_BLOCK_IMAGE_URL to branding.app_block_image_url,
            )) {
                val url = BrandingImages.displayableUrl(raw)
                if (url == null) prefs.remove(key) else prefs[key] = url
            }
        }
    }

    suspend fun saveDevPortalBlocked(blocked: Boolean) {
        dataStore.edit { prefs ->
            prefs[DEV_PORTAL_BLOCKED] = blocked
        }
    }

    suspend fun saveBypassBlocking(enabled: Boolean) {
        dataStore.edit { prefs ->
            prefs[BYPASS_BLOCKING] = enabled
        }
    }

    suspend fun saveStealthMode(enabled: Boolean) {
        dataStore.edit { prefs ->
            prefs[STEALTH_MODE] = enabled
        }
    }

    suspend fun saveFullTunnel(enabled: Boolean) {
        dataStore.edit { prefs ->
            prefs[FULL_TUNNEL] = enabled
        }
    }

    suspend fun saveHiddenScreenTimePackages(packages: Set<String>) {
        dataStore.edit { prefs ->
            if (packages.isEmpty()) {
                prefs.remove(HIDDEN_SCREEN_TIME_PACKAGES)
            } else {
                prefs[HIDDEN_SCREEN_TIME_PACKAGES] =
                    ScreenTimeCompletionLedger.encode(packages.toList())
            }
        }
    }

    suspend fun clearLockState() {
        dataStore.edit { prefs ->
            if (readLockState(prefs).lockedUntil != null) return@edit
            prefs.remove(LOCKED_UNTIL)
            prefs.remove(LOCK_IMAGE_URL)
            prefs.remove(LOCK_MESSAGE)
        }
    }

    suspend fun hasCompletedScreenTimeRequest(requestId: String): Boolean =
        ScreenTimeCompletionLedger.contains(completedScreenTimeRequestsFlow.first(), requestId)

    suspend fun markScreenTimeRequestCompleted(requestId: String) {
        dataStore.edit { prefs ->
            val updated = ScreenTimeCompletionLedger.mark(
                ScreenTimeCompletionLedger.decode(prefs[COMPLETED_SCREEN_TIME_REQUESTS]),
                requestId,
            )
            prefs[COMPLETED_SCREEN_TIME_REQUESTS] = ScreenTimeCompletionLedger.encode(updated)
        }
    }

    suspend fun saveAppBlockPolicy(policy: AppBlockPolicy): Boolean {
        var applied = false
        dataStore.edit { prefs ->
            val current = prefs[APP_BLOCK_POLICY]?.let { value ->
                runCatching {
                    Json { ignoreUnknownKeys = true }.decodeFromString<AppBlockPolicy>(value)
                }.getOrNull()
            }
            if (current == null || policy.revision > current.revision) {
                prefs[APP_BLOCK_POLICY] = Json.encodeToString(policy)
                applied = true
            }
        }
        return applied
    }

    suspend fun queueAppBlockAttempt(attempt: AppBlockAttempt): Boolean {
        var queued = false
        dataStore.edit { prefs ->
            val current = AppBlockAttemptLedger.decode(prefs[APP_BLOCK_ATTEMPTS])
            val updated = AppBlockAttemptLedger.append(current, attempt)
            queued = updated.size != current.size
            if (updated.isEmpty()) {
                prefs.remove(APP_BLOCK_ATTEMPTS)
            } else {
                prefs[APP_BLOCK_ATTEMPTS] = AppBlockAttemptLedger.encode(updated)
            }
        }
        return queued
    }

    suspend fun pendingAppBlockAttempts(): List<AppBlockAttempt> =
        appBlockAttemptsFlow.first().take(AppBlockAttemptLedger.MAX_UPLOAD_ATTEMPTS)

    suspend fun acknowledgeAppBlockAttempts(acknowledgedIds: Set<String>) {
        if (acknowledgedIds.isEmpty()) return
        dataStore.edit { prefs ->
            val remaining = AppBlockAttemptLedger.acknowledge(
                AppBlockAttemptLedger.decode(prefs[APP_BLOCK_ATTEMPTS]),
                acknowledgedIds,
            )
            if (remaining.isEmpty()) {
                prefs.remove(APP_BLOCK_ATTEMPTS)
            } else {
                prefs[APP_BLOCK_ATTEMPTS] = AppBlockAttemptLedger.encode(remaining)
            }
        }
    }

    internal fun appBlockQuotaStore(): AppBlockQuotaStore = AppBlockQuotaStore(dataStore)

    suspend fun clearLockStateAtRevision(revision: Long): Boolean {
        var cleared = false
        dataStore.edit { prefs ->
            if (readLockState(prefs).lockedUntil == null && (prefs[LOCK_REVISION] ?: 0L) == revision) {
                prefs.remove(LOCKED_UNTIL)
                prefs.remove(LOCK_IMAGE_URL)
                prefs.remove(LOCK_MESSAGE)
                cleared = true
            }
        }
        return cleared
    }

    /**
     * Terminal Secure Lock release for an authenticated server-side device
     * removal only. Ordinary cleanup ([clearLockState], [clearLockStateAtRevision],
     * [clear]) must never release an accepted lock.
     *
     * The device-protected marker is cleared first: clearing credentials alone
     * would let [readLockState] revive the terminated lock from the marker.
     * The lock revision is reset so a fresh enrollment starts from a clean
     * revision namespace (including a lower revision than the old enrollment).
     */
    internal suspend fun clearLockForAuthoritativeUnenrollment() {
        secureLockMarker?.clearForAuthoritativeUnenrollment()
        dataStore.edit { prefs ->
            invalidateLocalOverride(prefs)
            prefs[LOCK_REVISION] = UNENROLLED_LOCK_REVISION
            prefs.remove(LOCKED_UNTIL)
            prefs.remove(LOCK_IMAGE_URL)
            prefs.remove(LOCK_MESSAGE)
        }
    }

    suspend fun clear() {
        dataStore.edit { prefs ->
            val lock = readLockState(prefs)
            invalidateLocalOverride(prefs)
            prefs.clear()
            // Enrollment teardown is not an authenticated newer Unlock revision.
            writeLockState(prefs, lock)
        }
        // Media activity is enrollment-owned telemetry: never let a previous
        // enrollment's unsynced media upload under a fresh device identity.
        appContext?.let { MediaActivityStore(it).clear() }
    }

    private val localJson = Json { ignoreUnknownKeys = true }

    private fun enrollmentBinding(prefs: Preferences): String? {
        val token = prefs[DEVICE_ID]?.takeIf { it.isNotEmpty() } ?: return null
        val generation = prefs[ENROLLMENT_GENERATION]?.takeIf { it.isNotEmpty() } ?: return null
        return java.security.MessageDigest.getInstance("SHA-256")
            .digest("$token\n$generation".toByteArray()).joinToString("") { "%02x".format(it) }
    }

    private fun invalidateLocalOverride(prefs: MutablePreferences) {
        secureLockMarker?.invalidateOverride()
        prefs.remove(LOCAL_LOCK_AUTHORIZATION)
        prefs.remove(LOCAL_OVERRIDE_REVISION)
        prefs.remove(LOCAL_OVERRIDE_BINDING)
        prefs.remove(LOCAL_OVERRIDE_EVENTS)
        prefs.remove(LOCAL_OVERRIDE_PENDING_EVENT)
    }

    internal suspend fun localLockAuthorization(): LocalLockAuthorization? {
        val prefs = dataStore.data.first()
        return prefs[LOCAL_LOCK_AUTHORIZATION]?.let {
            runCatching { localJson.decodeFromString<LocalLockAuthorization>(it) }.getOrNull()
        }?.takeIf { it.enrollment_generation == prefs[ENROLLMENT_GENERATION] && !prefs[DEVICE_ID].isNullOrEmpty() }
    }

    internal suspend fun syncLocalLockAuthorization(
        identity: EnrollmentIdentity,
        authorization: LocalLockAuthorization,
    ): Boolean {
        var accepted = false
        dataStore.edit { prefs ->
            if (prefs[DEVICE_ID] != identity.token || prefs[ENROLLMENT_GENERATION] != identity.generation ||
                authorization.enrollment_generation != identity.generation || authorization.version < 0) return@edit
            val previous = prefs[LOCAL_LOCK_AUTHORIZATION]?.let {
                runCatching { localJson.decodeFromString<LocalLockAuthorization>(it) }.getOrNull()
            }
            if (previous != null && previous.version > authorization.version) return@edit
            prefs[LOCAL_LOCK_AUTHORIZATION] = localJson.encodeToString(authorization)
            accepted = true
        }
        return accepted
    }

    /** Stage the audit before the bound release, without changing teacher lock intent. */
    internal suspend fun overrideLocalLock(
        identity: EnrollmentIdentity,
        revision: Long,
        authorization: LocalLockAuthorization,
        lease: LocalOverrideLease,
    ): Boolean {
        var accepted = false
        dataStore.edit { prefs ->
            val state = readLockState(prefs)
            if (!state.effectiveLocked || state.revision != revision ||
                prefs[DEVICE_ID] != identity.token || prefs[ENROLLMENT_GENERATION] != identity.generation ||
                prefs[LOCAL_LOCK_AUTHORIZATION] != localJson.encodeToString(authorization)) return@edit
            val verifier = authorization.verifier ?: return@edit
            if (enrollmentBinding(prefs) == null) return@edit
            val events = pendingLocalOverrides(prefs)
            // Never drop an unaudited success to make room for another one.
            if (events.size >= 256) return@edit
            val event = LocalLockOverrideEvent(
                java.util.UUID.randomUUID().toString(), identity.generation, revision,
                verifier.credential_reference, authorization.version, Instant.now().toString(),
            )
            prefs[LOCAL_OVERRIDE_PENDING_EVENT] = localJson.encodeToString(event)
            accepted = true
        }
        if (accepted) dataStore.edit { prefs ->
            val state = readLockState(prefs)
            if (prefs[DEVICE_ID] != identity.token || prefs[ENROLLMENT_GENERATION] != identity.generation ||
                state.revision != revision || !state.effectiveLocked ||
                prefs[LOCAL_LOCK_AUTHORIZATION] != localJson.encodeToString(authorization)) {
                accepted = false
                return@edit
            }
            val binding = requireNotNull(enrollmentBinding(prefs))
            accepted = lease.commit {
                // Audit is already durable. If this credential write is interrupted,
                // the bound DP override recovers it without losing the audit event.
                secureLockMarker?.let { check(it.overrideCurrent(revision, binding)) { "Cannot persist local override for boot" } }
                prefs[LOCAL_OVERRIDE_REVISION] = revision
                prefs[LOCAL_OVERRIDE_BINDING] = binding
                prefs[LOCAL_OVERRIDE_EVENTS] = localJson.encodeToString(pendingLocalOverrides(prefs))
                prefs.remove(LOCAL_OVERRIDE_PENDING_EVENT)
            }
        }
        if (!accepted) dataStore.edit { it.remove(LOCAL_OVERRIDE_PENDING_EVENT) }
        return accepted
    }

    private fun pendingLocalOverrides(prefs: Preferences): List<LocalLockOverrideEvent> {
        val committed = prefs[LOCAL_OVERRIDE_EVENTS]?.let {
            runCatching { localJson.decodeFromString<List<LocalLockOverrideEvent>>(it) }.getOrNull()
        }.orEmpty()
        val pending = prefs[LOCAL_OVERRIDE_PENDING_EVENT]?.let {
            runCatching { localJson.decodeFromString<LocalLockOverrideEvent>(it) }.getOrNull()
        }
        val marker = secureLockMarker?.read()
        // Recover an interrupted credential write only after the bound boot
        // marker proves the success committed. A staged attempt is never uploaded.
        val success = pending?.takeIf {
            (marker?.overrideRevision == it.lock_revision && marker.enrollmentBinding == enrollmentBinding(prefs)) ||
                (prefs[LOCAL_OVERRIDE_REVISION] == it.lock_revision && prefs[LOCAL_OVERRIDE_BINDING] == enrollmentBinding(prefs))
        }
        return (committed + listOfNotNull(success)).distinctBy { it.client_event_id }
    }

    internal suspend fun pendingLocalOverrides(): List<LocalLockOverrideEvent> =
        pendingLocalOverrides(dataStore.data.first()).take(10)

    internal suspend fun acknowledgeLocalOverrides(ids: List<String>) {
        dataStore.edit { prefs ->
            val remaining = pendingLocalOverrides(prefs).filterNot { it.client_event_id in ids }
            prefs[LOCAL_OVERRIDE_EVENTS] = localJson.encodeToString(remaining)
            // Recover once into the normal queue; remove an acknowledged staged success.
            val pending = prefs[LOCAL_OVERRIDE_PENDING_EVENT]?.let {
                runCatching { localJson.decodeFromString<LocalLockOverrideEvent>(it) }.getOrNull()
            }
            if (pending?.client_event_id in ids || remaining.any { it.client_event_id == pending?.client_event_id }) {
                prefs.remove(LOCAL_OVERRIDE_PENDING_EVENT)
            }
        }
    }

    private fun readLockState(prefs: Preferences): StoredLockState {
        val state = recoverSecureLockState(StoredLockState(
            revision = prefs[LOCK_REVISION] ?: 0L,
            lockedUntil = prefs[LOCKED_UNTIL],
            message = prefs[LOCK_MESSAGE],
            imageUrl = prefs[LOCK_IMAGE_URL],
        ), secureLockMarker?.read())
        val binding = enrollmentBinding(prefs)
        val marker = secureLockMarker?.read()
        val bootOverride = marker?.overrideRevision?.takeIf { marker.enrollmentBinding == binding && binding != null }
        val overridden = (bootOverride ?: prefs[LOCAL_OVERRIDE_REVISION])?.takeIf {
            binding != null && (bootOverride != null || prefs[LOCAL_OVERRIDE_BINDING] == binding) && it == state.revision
        }
        return state.copy(overrideRevision = overridden)
    }

    private fun writeLockState(prefs: MutablePreferences, state: StoredLockState) {
        prefs[LOCK_REVISION] = state.revision
        val lockedUntil = state.lockedUntil
        if (lockedUntil == null) {
            prefs.remove(LOCKED_UNTIL)
        } else {
            prefs[LOCKED_UNTIL] = lockedUntil
        }
        val message = state.message
        if (message == null) {
            prefs.remove(LOCK_MESSAGE)
        } else {
            prefs[LOCK_MESSAGE] = message
        }
        val imageUrl = state.imageUrl
        if (imageUrl == null) {
            prefs.remove(LOCK_IMAGE_URL)
        } else {
            prefs[LOCK_IMAGE_URL] = imageUrl
        }
    }
}
