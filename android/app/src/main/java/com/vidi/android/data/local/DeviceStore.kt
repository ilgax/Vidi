package com.vidi.android.data.local

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.booleanPreferencesKey
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.longPreferencesKey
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

class DeviceStore(private val context: Context) {
    companion object {
        val DEVICE_ID = stringPreferencesKey("device_id")
        val STATUS = stringPreferencesKey("status")
        val PUSH_TOKEN = stringPreferencesKey("push_token")
        val LOCKED_UNTIL = stringPreferencesKey("locked_until")
        val LOCK_IMAGE_URL = stringPreferencesKey("lock_image_url")
        val LOCK_MESSAGE = stringPreferencesKey("lock_message")
        val LOCK_REVISION = longPreferencesKey("lock_revision")
        val DEV_MODE = booleanPreferencesKey("dev_mode")
        val COMPLETED_SCREEN_TIME_REQUESTS =
            stringPreferencesKey("completed_screen_time_requests")
    }

    val deviceIdFlow: Flow<String?> = context.dataStore.data.map { it[DEVICE_ID] }
    val statusFlow: Flow<String?> = context.dataStore.data.map { it[STATUS] }
    val pushTokenFlow: Flow<String?> = context.dataStore.data.map { it[PUSH_TOKEN] }
    val lockedUntilFlow: Flow<String?> = context.dataStore.data.map { it[LOCKED_UNTIL] }
    val lockImageUrlFlow: Flow<String?> = context.dataStore.data.map { it[LOCK_IMAGE_URL] }
    val lockMessageFlow: Flow<String?> = context.dataStore.data.map { it[LOCK_MESSAGE] }
    val lockRevisionFlow: Flow<Long> = context.dataStore.data.map { it[LOCK_REVISION] ?: 0L }
    val devModeFlow: Flow<Boolean> = context.dataStore.data.map { it[DEV_MODE] ?: false }
    val completedScreenTimeRequestsFlow: Flow<List<String>> =
        context.dataStore.data.map { preferences ->
            ScreenTimeCompletionLedger.decode(preferences[COMPLETED_SCREEN_TIME_REQUESTS])
        }

    suspend fun saveDeviceData(deviceId: String, status: String) {
        context.dataStore.edit { prefs ->
            prefs[DEVICE_ID] = deviceId
            prefs[STATUS] = status
        }
    }

    suspend fun saveStatus(status: String) {
        context.dataStore.edit { prefs ->
            prefs[STATUS] = status
        }
    }

    suspend fun savePushToken(token: String) {
        context.dataStore.edit { prefs ->
            prefs[PUSH_TOKEN] = token
        }
    }

    suspend fun saveLockState(
        until: String,
        imageUrl: String? = null,
        message: String? = null,
        revision: Long = 0L,
    ) {
        context.dataStore.edit { prefs ->
            prefs[LOCKED_UNTIL] = until
            prefs[LOCK_REVISION] = revision
            if (imageUrl != null) {
                prefs[LOCK_IMAGE_URL] = imageUrl
            } else {
                prefs.remove(LOCK_IMAGE_URL)
            }
            if (message != null) {
                prefs[LOCK_MESSAGE] = message
            } else {
                prefs.remove(LOCK_MESSAGE)
            }
        }
    }

    suspend fun saveDevMode(enabled: Boolean) {
        context.dataStore.edit { prefs ->
            prefs[DEV_MODE] = enabled
        }
    }

    suspend fun clearLockState() {
        context.dataStore.edit { prefs ->
            prefs.remove(LOCKED_UNTIL)
            prefs.remove(LOCK_IMAGE_URL)
            prefs.remove(LOCK_MESSAGE)
        }
    }

    suspend fun hasCompletedScreenTimeRequest(requestId: String): Boolean =
        ScreenTimeCompletionLedger.contains(completedScreenTimeRequestsFlow.first(), requestId)

    suspend fun markScreenTimeRequestCompleted(requestId: String) {
        context.dataStore.edit { prefs ->
            val updated = ScreenTimeCompletionLedger.mark(
                ScreenTimeCompletionLedger.decode(prefs[COMPLETED_SCREEN_TIME_REQUESTS]),
                requestId,
            )
            prefs[COMPLETED_SCREEN_TIME_REQUESTS] = ScreenTimeCompletionLedger.encode(updated)
        }
    }

    suspend fun clearLockStateAtRevision(revision: Long) {
        context.dataStore.edit { prefs ->
            prefs.remove(LOCKED_UNTIL)
            prefs.remove(LOCK_IMAGE_URL)
            prefs.remove(LOCK_MESSAGE)
            prefs[LOCK_REVISION] = revision
        }
    }

    suspend fun clear() {
        context.dataStore.edit { it.clear() }
    }
}
