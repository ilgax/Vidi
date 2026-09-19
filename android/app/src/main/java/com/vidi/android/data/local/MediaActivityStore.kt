package com.vidi.android.data.local

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import com.vidi.android.worker.MediaActivityStoreState
import kotlinx.coroutines.flow.first
import kotlinx.serialization.decodeFromString
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

val Context.mediaActivityDataStore: DataStore<Preferences> by preferencesDataStore(
    name = "media_activity",
)

/**
 * Durable outbox for media activity. The existing telemetry convention is a
 * serialized preference snapshot with client-generated ids, so retries and
 * process death cannot duplicate server rows.
 */
interface MediaActivityPersistence {
    suspend fun load(): MediaActivityStoreState
    suspend fun save(state: MediaActivityStoreState)
    suspend fun clear()
}

class MediaActivityStore(
    private val dataStore: DataStore<Preferences>,
) : MediaActivityPersistence {
    constructor(context: Context) : this(context.applicationContext.mediaActivityDataStore)

    override suspend fun load(): MediaActivityStoreState {
        val prefs = dataStore.data.first()
        val raw = prefs[MEDIA_ACTIVITY_STATE] ?: return MediaActivityStoreState()
        return runCatching { json.decodeFromString<MediaActivityStoreState>(raw) }
            .getOrDefault(MediaActivityStoreState())
    }

    override suspend fun save(state: MediaActivityStoreState) {
        val encoded = json.encodeToString(state)
        dataStore.edit { prefs ->
            prefs[MEDIA_ACTIVITY_STATE] = encoded
        }
    }

    override suspend fun clear() {
        dataStore.edit { prefs ->
            prefs.remove(MEDIA_ACTIVITY_STATE)
        }
    }

    companion object {
        val MEDIA_ACTIVITY_STATE = stringPreferencesKey("media_activity_state")
        private val json = Json { ignoreUnknownKeys = true }
    }
}