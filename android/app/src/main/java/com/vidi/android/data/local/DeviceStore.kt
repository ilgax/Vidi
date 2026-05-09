package com.vidi.android.data.local

import android.content.Context
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.stringPreferencesKey
import androidx.datastore.preferences.preferencesDataStore
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.map

val Context.dataStore: DataStore<Preferences> by preferencesDataStore(name = "device_prefs")

class DeviceStore(private val context: Context) {
    companion object {
        val DEVICE_ID = stringPreferencesKey("device_id")
        val STATUS = stringPreferencesKey("status")
        val PUSH_TOKEN = stringPreferencesKey("push_token")
    }

    val deviceIdFlow: Flow<String?> = context.dataStore.data.map { it[DEVICE_ID] }
    val statusFlow: Flow<String?> = context.dataStore.data.map { it[STATUS] }
    val pushTokenFlow: Flow<String?> = context.dataStore.data.map { it[PUSH_TOKEN] }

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

    suspend fun clear() {
        context.dataStore.edit { it.clear() }
    }
}
