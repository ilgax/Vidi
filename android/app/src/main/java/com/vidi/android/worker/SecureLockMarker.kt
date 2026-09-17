package com.vidi.android.worker

import android.content.Context
import com.vidi.android.data.local.StoredLockState

internal data class SecureLockMarker(val revision: Long, val active: Boolean)

/** Only revision and enforcement intent are accessible before credential unlock. */
internal interface SecureLockMarkerPersistence {
    fun read(): SecureLockMarker?
    fun commit(state: StoredLockState)
}

internal class SecureLockMarkerStore(context: Context) : SecureLockMarkerPersistence {
    companion object { private val writes = Any() }
    private val preferences = context.createDeviceProtectedStorageContext()
        .getSharedPreferences("secure_lock", Context.MODE_PRIVATE)

    override fun read(): SecureLockMarker? = if (preferences.contains("revision")) {
        SecureLockMarker(preferences.getLong("revision", 0), preferences.getBoolean("active", false))
    } else null

    override fun commit(state: StoredLockState) = synchronized(writes) {
        val current = read()
        if (current != null && current.revision >= state.revision) return@synchronized
        check(preferences.edit().putLong("revision", state.revision)
            .putBoolean("active", state.lockedUntil != null).commit()) {
            "Secure Lock intent could not be persisted"
        }
    }
}

/** Recover an interrupted credential-store write without reviving an older lock. */
internal fun recoverSecureLockState(stored: StoredLockState, marker: SecureLockMarker?): StoredLockState {
    if (marker == null || marker.revision < stored.revision) return stored
    if (marker.revision == stored.revision && marker.active == (stored.lockedUntil != null)) return stored
    return StoredLockState(marker.revision, if (marker.active) "indefinite" else null)
}
