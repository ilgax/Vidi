package com.vidi.android.worker

import android.content.Context
import android.os.SystemClock
import android.util.Log
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.MediaActivityPersistence
import com.vidi.android.data.local.MediaActivityStore
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * Process-wide serialization point for media activity state. MediaSession
 * callbacks, the upload worker and unenrollment all mutate the same durable
 * outbox, so every read-modify-write is serialized and persisted here.
 *
 * Recording is gated on enrollment. Without a device identity no media is
 * recorded or uploaded, so media observed during an unenrolled period can
 * never leak into a later enrollment. The gate is evaluated inside the mutex,
 * which orders it against [clear] and device-store clearing.
 */
class MediaActivityRuntime internal constructor(
    private val persistence: MediaActivityPersistence,
    private val elapsedClock: () -> Long = { SystemClock.elapsedRealtime() },
    private val wallClock: () -> Long = { System.currentTimeMillis() },
    private val debugLog: (String) -> Unit = {},
    private val enrollmentState: Flow<Boolean> = flowOf(true),
) {
    private val mutex = Mutex()
    private var machine: MediaActivityStateMachine? = null

    /** Emits enrollment transitions so the collector can resync live sessions. */
    val enrollment: Flow<Boolean> = enrollmentState.distinctUntilChanged()

    private suspend fun isEnrolled(): Boolean = enrollmentState.first()

    private suspend fun loaded(): MediaActivityStateMachine {
        machine?.let { return it }
        val restored = MediaActivityStateMachine(persistence.load(), debugLog = debugLog)
        restored.recover()
        machine = restored
        persistence.save(restored.snapshot())
        return restored
    }

    suspend fun onSessionAdded(
        sessionKey: String,
        packageName: String,
        appName: String,
        metadata: MediaMetadataFields,
        playing: Boolean,
    ) = mutate { it.onSessionAdded(sessionKey, packageName, appName, metadata, playing, elapsedClock(), wallClock()) }

    suspend fun onPlaybackChanged(sessionKey: String, playing: Boolean, endReason: String) =
        mutate { it.onPlaybackChanged(sessionKey, playing, endReason, elapsedClock(), wallClock()) }

    suspend fun onMetadataChanged(sessionKey: String, metadata: MediaMetadataFields) =
        mutate { it.onMetadataChanged(sessionKey, metadata, elapsedClock(), wallClock()) }

    suspend fun onSessionRemoved(sessionKey: String) =
        mutate { it.onSessionRemoved(sessionKey, elapsedClock(), wallClock()) }

    suspend fun checkpoint() = mutate { it.checkpoint(elapsedClock(), wallClock()) }

    suspend fun hasPendingUploads(): Boolean = mutex.withLock {
        if (!isEnrolled()) return@withLock false
        loaded().hasPendingUploads()
    }

    suspend fun pendingUploads(limit: Int): List<MediaActivityRecord> = mutex.withLock {
        if (!isEnrolled()) return@withLock emptyList()
        loaded().pendingUploads(limit)
    }

    suspend fun markUploaded(committedIntervalIds: Collection<String>): Boolean = mutex.withLock {
        if (!isEnrolled()) return@withLock false
        val restored = loaded()
        val changed = restored.markUploaded(committedIntervalIds)
        if (changed) persistence.save(restored.snapshot())
        changed
    }

    suspend fun removeIntervals(clientIntervalIds: Collection<String>) {
        if (clientIntervalIds.isEmpty()) return
        mutex.withLock {
            if (!isEnrolled()) return@withLock
            val restored = loaded()
            restored.removeIntervals(clientIntervalIds)
            persistence.save(restored.snapshot())
        }
    }

    suspend fun removeActivities(activityIds: Collection<String>) {
        if (activityIds.isEmpty()) return
        mutex.withLock {
            if (!isEnrolled()) return@withLock
            val restored = loaded()
            restored.removeActivities(activityIds)
            persistence.save(restored.snapshot())
        }
    }

    /** Authoritative unenrollment: terminal and never gated. */
    suspend fun clear() {
        mutex.withLock {
            persistence.clear()
            machine = null
        }
    }

    private suspend fun mutate(block: (MediaActivityStateMachine) -> Unit) {
        mutex.withLock {
            if (!isEnrolled()) return@withLock
            val restored = loaded()
            block(restored)
            persistence.save(restored.snapshot())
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
                        enrollmentState = deviceStore.deviceIdFlow.map { !it.isNullOrEmpty() },
                    ).also { instance = it }
                }
            }
    }
}