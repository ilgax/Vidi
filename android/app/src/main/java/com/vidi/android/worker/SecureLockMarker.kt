package com.vidi.android.worker

import android.content.Context
import com.vidi.android.data.local.StoredLockState

internal data class SecureLockMarker(
    val revision: Long,
    val active: Boolean,
    val overrideRevision: Long? = null,
    val enrollmentBinding: String? = null,
) {
    val overridden: Boolean get() = overrideRevision == revision &&
        enrollmentBinding?.matches(Regex("[0-9a-f]{64}")) == true
}

/** Only enforcement metadata and a hashed enrollment binding are accessible before credential unlock. */
internal interface SecureLockMarkerPersistence {
    fun read(): SecureLockMarker?
    fun commit(state: StoredLockState)
    fun overrideCurrent(revision: Long, binding: String): Boolean = false
    fun invalidateOverride() {}

    /**
     * Terminal reset for authoritative server-side enrollment termination ONLY.
     * This is the single operation allowed to bypass the marker's normal
     * monotonic-revision protection. Ordinary lock/unlock handling must use
     * [commit] and keeps its monotonic guarantees.
     */
    fun clearForAuthoritativeUnenrollment()
}

/**
 * A marker is only persisted when it can still matter after a restart: an
 * active intent or a non-zero revision. Writing an inactive revision-0 marker
 * for a fresh/unenrolled identity would otherwise become a tombstone that
 * blocks the next enrollment from persisting its own revision 0 or 1.
 */
internal fun shouldCommitSecureLockMarker(
    current: SecureLockMarker?,
    state: StoredLockState,
): Boolean = when {
    current == null -> state.revision > 0L || state.lockedUntil != null
    current.revision >= state.revision -> false
    else -> true
}

internal class SecureLockMarkerStore(context: Context) : SecureLockMarkerPersistence {
    companion object { private val writes = Any() }
    private val preferences = context.createDeviceProtectedStorageContext()
        .getSharedPreferences("secure_lock", Context.MODE_PRIVATE)

    override fun read(): SecureLockMarker? = if (preferences.contains("revision")) {
        SecureLockMarker(preferences.getLong("revision", 0), preferences.getBoolean("active", false),
            if (preferences.contains("override_revision")) preferences.getLong("override_revision", -1) else null,
            preferences.getString("enrollment_binding", null))
    } else null

    override fun commit(state: StoredLockState) = synchronized(writes) {
        if (!shouldCommitSecureLockMarker(read(), state)) return@synchronized
        check(preferences.edit().putLong("revision", state.revision)
            .putBoolean("active", state.lockedUntil != null).commit()) {
            "Secure Lock intent could not be persisted"
        }
    }

    override fun overrideCurrent(revision: Long, binding: String): Boolean = synchronized(writes) {
        val marker = read() ?: return@synchronized false
        if (marker.revision != revision || !marker.active) return@synchronized false
        preferences.edit().putLong("override_revision", revision)
            .putString("enrollment_binding", binding).commit()
    }

    override fun invalidateOverride() = synchronized(writes) {
        check(preferences.edit().remove("override_revision").remove("enrollment_binding").commit())
    }

    override fun clearForAuthoritativeUnenrollment() = synchronized(writes) {
        check(preferences.edit().remove("revision").remove("active").remove("override_revision").remove("enrollment_binding").commit()) {
            "Secure Lock marker could not be cleared"
        }
    }
}

/** Recover an interrupted credential-store write without reviving an older lock. */
internal fun recoverSecureLockState(stored: StoredLockState, marker: SecureLockMarker?): StoredLockState {
    if (marker == null || marker.revision < stored.revision) return stored
    if (marker.revision == stored.revision && marker.active == (stored.lockedUntil != null)) return stored
    return StoredLockState(marker.revision, if (marker.active) "indefinite" else null)
}
