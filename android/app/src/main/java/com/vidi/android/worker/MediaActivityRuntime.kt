package com.vidi.android.worker

import android.content.Context
import android.os.SystemClock
import android.util.Log
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.EnrollmentIdentity
import com.vidi.android.data.local.MediaActivityPersistence
import com.vidi.android.data.local.MediaActivityStore
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * Process-wide serialization point for media activity state. MediaSession
 * callbacks, the upload worker and unenrollment all mutate the same durable
 * outbox, so every read-modify-write is serialized and persisted here.
 *
 * Recording and upload are gated on the exact enrollment identity. The outbox
 * is stamped with the enrollment generation that produced it and discarded when
 * it no longer matches, so media from one enrollment can never be uploaded
 * under another.
 */
class MediaActivityRuntime internal constructor(
    private val persistence: MediaActivityPersistence,
    private val elapsedClock: () -> Long = { SystemClock.elapsedRealtime() },
    private val wallClock: () -> Long = { System.currentTimeMillis() },
    private val debugLog: (String) -> Unit = {},
    private val enrollmentSource: MediaActivityEnrollmentSource = StaticEnrollmentSource(
        EnrollmentIdentity("test-token", "test-generation"),
    ),
) {
    private val mutex = Mutex()
    private var machine: MediaActivityStateMachine? = null
    private var machineGeneration: String? = null
    private var timebase: MediaTimebase? = null

    /** Emits enrollment transitions so the collector can resync live sessions. */
    val enrollment: Flow<Boolean> = enrollmentSource.active.distinctUntilChanged()

    internal suspend fun currentEnrollment(): EnrollmentIdentity? = enrollmentSource.current()

    private suspend fun loaded(identity: EnrollmentIdentity): MediaActivityStateMachine {
        val generation = identity.generation
        machine?.let { current ->
            if (machineGeneration == generation) return current
            // Enrollment changed inside the process: never attribute in-memory
            // state to the new enrollment.
            machine = null
            machineGeneration = null
            timebase = null
        }

        val persisted = persistence.load()
        val belongsToCurrent = persisted.enrollment_generation == generation
        if (!belongsToCurrent &&
            (persisted.activities.isNotEmpty() || persisted.active_sessions.isNotEmpty())
        ) {
            debugLog("discarded media activity from a previous enrollment")
            persistence.clear()
        }
        val state = if (belongsToCurrent) persisted else MediaActivityStoreState()
        val restoredTimebase = MediaTimebase(state.timebase)
        timebase = restoredTimebase
        val nowWall = restoredTimebase.project(elapsedClock(), wallClock())

        val restored = MediaActivityStateMachine(state, debugLog = debugLog)
        restored.recover()
        // Expired data is pruned on load/reconnect without waiting for a new
        // MediaSession event, including acknowledged merge-tail history.
        restored.pruneExpired(nowWall)
        machine = restored
        machineGeneration = generation
        persist(restored, generation)
        return restored
    }

    private suspend fun persist(restored: MediaActivityStateMachine, generation: String) {
        persistence.save(
            restored.snapshot().copy(
                enrollment_generation = generation,
                timebase = timebase?.state(),
            ),
        )
    }

    suspend fun onSessionAdded(
        sessionKey: String,
        packageName: String,
        appName: String,
        metadata: MediaMetadataFields,
        playing: Boolean,
    ) = mutate { restored, elapsed, wall ->
        restored.onSessionAdded(sessionKey, packageName, appName, metadata, playing, elapsed, wall)
    }

    suspend fun onPlaybackChanged(sessionKey: String, playing: Boolean, endReason: String) =
        mutate { restored, elapsed, wall ->
            restored.onPlaybackChanged(sessionKey, playing, endReason, elapsed, wall)
        }

    suspend fun onMetadataChanged(sessionKey: String, metadata: MediaMetadataFields) =
        mutate { restored, elapsed, wall ->
            restored.onMetadataChanged(sessionKey, metadata, elapsed, wall)
        }

    suspend fun onSessionRemoved(sessionKey: String) =
        mutate { restored, elapsed, wall ->
            restored.onSessionRemoved(sessionKey, elapsed, wall)
        }

    suspend fun checkpoint() = mutate { restored, elapsed, wall ->
        restored.checkpoint(elapsed, wall)
    }

    suspend fun hasPendingUploads(): Boolean = mutex.withLock {
        val identity = enrollmentSource.current() ?: return@withLock false
        val restored = loaded(identity)
        pruneExpiredIfNeeded(restored, identity)
        restored.hasPendingUploads()
    }

    suspend fun pendingUploads(limit: Int): List<MediaActivityRecord> = mutex.withLock {
        val identity = enrollmentSource.current() ?: return@withLock emptyList()
        val restored = loaded(identity)
        pruneExpiredIfNeeded(restored, identity)
        restored.pendingUploads(limit)
    }

    private suspend fun pruneExpiredIfNeeded(
        restored: MediaActivityStateMachine,
        identity: EnrollmentIdentity,
    ) {
        val wall = requireNotNull(timebase).project(elapsedClock(), wallClock())
        if (restored.pruneExpired(wall)) {
            persist(restored, identity.generation)
        }
    }

    suspend fun markUploaded(committedIntervalIds: Collection<String>): Boolean = mutex.withLock {
        val identity = enrollmentSource.current() ?: return@withLock false
        val restored = loaded(identity)
        val changed = restored.markUploaded(committedIntervalIds)
        if (changed) persist(restored, identity.generation)
        changed
    }

    suspend fun removeIntervals(clientIntervalIds: Collection<String>) {
        if (clientIntervalIds.isEmpty()) return
        mutex.withLock {
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = loaded(identity)
            restored.removeIntervals(clientIntervalIds)
            persist(restored, identity.generation)
        }
    }

    suspend fun removeActivities(activityIds: Collection<String>) {
        if (activityIds.isEmpty()) return
        mutex.withLock {
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = loaded(identity)
            restored.removeActivities(activityIds)
            persist(restored, identity.generation)
        }
    }

    suspend fun quarantineActivities(activityIds: Collection<String>) {
        if (activityIds.isEmpty()) return
        mutex.withLock {
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = loaded(identity)
            restored.quarantineActivities(activityIds)
            persist(restored, identity.generation)
        }
    }

    /** Authoritative unenrollment: terminal and never gated. */
    suspend fun clear() {
        mutex.withLock {
            persistence.clear()
            machine = null
            machineGeneration = null
            timebase = null
        }
    }

    private suspend fun mutate(
        block: (MediaActivityStateMachine, Long, Long) -> Unit,
    ) {
        mutex.withLock {
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = loaded(identity)
            val elapsed = elapsedClock()
            val wall = requireNotNull(timebase).project(elapsed, wallClock())
            block(restored, elapsed, wall)
            persist(restored, identity.generation)
        }
    }

    companion object {
        @Volatile
        private var instance: MediaActivityRuntime? = null

        fun get(context: Context): MediaActivityRuntime =
            instance ?: synchronized(this) {
                instance ?: run {
                    val deviceStore = DeviceStore(context.applicationContext)
                    MediaActivityRuntime(
                        MediaActivityStore(context.applicationContext),
                        debugLog = { Log.d("MediaActivity", it) },
                        enrollmentSource = DeviceStoreEnrollmentSource(deviceStore),
                    ).also { instance = it }
                }
            }
    }
}

internal class StaticEnrollmentSource(
    private val identity: EnrollmentIdentity?,
) : MediaActivityEnrollmentSource {
    private val state = MutableStateFlow(identity)

    override suspend fun current(): EnrollmentIdentity? = state.value

    override val active: Flow<Boolean> = state.map { it != null }
}