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
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.map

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

internal data class StoredLockState(
    val revision: Long = 0L,
    val lockedUntil: String? = null,
    val message: String? = null,
    val imageUrl: String? = null,
)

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
        val STATUS = stringPreferencesKey("status")
        val PUSH_TOKEN = stringPreferencesKey("push_token")
        val LOCKED_UNTIL = stringPreferencesKey("locked_until")
        val LOCK_IMAGE_URL = stringPreferencesKey("lock_image_url")
        val LOCK_MESSAGE = stringPreferencesKey("lock_message")
        val LOCK_REVISION = longPreferencesKey("lock_revision")
        val DEV_MODE = booleanPreferencesKey("dev_mode")
        val DEV_PORTAL_BLOCKED = booleanPreferencesKey("dev_portal_blocked")
        val STEALTH_MODE = booleanPreferencesKey("stealth_mode")
        val HIDDEN_SCREEN_TIME_PACKAGES = stringPreferencesKey("hidden_screen_time_packages")
        val COMPLETED_SCREEN_TIME_REQUESTS =
            stringPreferencesKey("completed_screen_time_requests")
    }

    val deviceIdFlow: Flow<String?> = dataStore.data.map { it[DEVICE_ID] }
    val statusFlow: Flow<String?> = dataStore.data.map { it[STATUS] }
    val pushTokenFlow: Flow<String?> = dataStore.data.map { it[PUSH_TOKEN] }
    val lockedUntilFlow: Flow<String?> = dataStore.data.map { it[LOCKED_UNTIL] }
    val lockImageUrlFlow: Flow<String?> = dataStore.data.map { it[LOCK_IMAGE_URL] }
    val lockMessageFlow: Flow<String?> = dataStore.data.map { it[LOCK_MESSAGE] }
    val lockRevisionFlow: Flow<Long> = dataStore.data.map { it[LOCK_REVISION] ?: 0L }
    internal val lockStateFlow: Flow<StoredLockState> = dataStore.data.map(::readLockState)
    val devModeFlow: Flow<Boolean> = dataStore.data.map { it[DEV_MODE] ?: false }
    val devPortalBlockedFlow: Flow<Boolean> =
        dataStore.data.map { it[DEV_PORTAL_BLOCKED] ?: false }
    val stealthModeFlow: Flow<Boolean> = dataStore.data.map { it[STEALTH_MODE] ?: false }
    val hiddenScreenTimePackagesFlow: Flow<Set<String>> = dataStore.data.map { preferences ->
        ScreenTimeCompletionLedger.decode(preferences[HIDDEN_SCREEN_TIME_PACKAGES]).toSet()
    }
    val completedScreenTimeRequestsFlow: Flow<List<String>> =
        dataStore.data.map { preferences ->
            ScreenTimeCompletionLedger.decode(preferences[COMPLETED_SCREEN_TIME_REQUESTS])
        }

    suspend fun saveDeviceData(deviceId: String, status: String) {
        dataStore.edit { prefs ->
            prefs[DEVICE_ID] = deviceId
            prefs[STATUS] = status
        }
    }

    suspend fun saveStatus(status: String) {
        dataStore.edit { prefs ->
            prefs[STATUS] = status
        }
    }

    suspend fun savePushToken(token: String) {
        dataStore.edit { prefs ->
            prefs[PUSH_TOKEN] = token
        }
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
                state.revision == current.revision && !allowEqualRevision -> {
                    result = LockStateUpdateResult(LockStateUpdateStatus.UNCHANGED, current)
                }
                state.revision == current.revision && state == current -> {
                    result = LockStateUpdateResult(LockStateUpdateStatus.UNCHANGED, current)
                }
                else -> {
                    writeLockState(prefs, state)
                    result = LockStateUpdateResult(LockStateUpdateStatus.APPLIED, state)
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

    suspend fun saveDevMode(enabled: Boolean) {
        dataStore.edit { prefs ->
            prefs[DEV_MODE] = enabled
        }
    }

    suspend fun saveDevPortalBlocked(blocked: Boolean) {
        dataStore.edit { prefs ->
            prefs[DEV_PORTAL_BLOCKED] = blocked
        }
    }

    suspend fun saveStealthMode(enabled: Boolean) {
        dataStore.edit { prefs ->
            prefs[STEALTH_MODE] = enabled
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

    suspend fun clearLockStateAtRevision(revision: Long): Boolean {
        var cleared = false
        dataStore.edit { prefs ->
            if ((prefs[LOCK_REVISION] ?: 0L) == revision) {
                prefs.remove(LOCKED_UNTIL)
                prefs.remove(LOCK_IMAGE_URL)
                prefs.remove(LOCK_MESSAGE)
                cleared = true
            }
        }
        return cleared
    }

    suspend fun clear() {
        dataStore.edit { it.clear() }
    }

    private fun readLockState(prefs: Preferences): StoredLockState = StoredLockState(
        revision = prefs[LOCK_REVISION] ?: 0L,
        lockedUntil = prefs[LOCKED_UNTIL],
        message = prefs[LOCK_MESSAGE],
        imageUrl = prefs[LOCK_IMAGE_URL],
    )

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
