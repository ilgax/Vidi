package com.vidi.android.worker

import android.content.Context
import android.os.SystemClock
import android.util.Log
import com.vidi.android.data.local.MediaActivityPersistence
import com.vidi.android.data.local.MediaActivityStore
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/**
 * Process-wide serialization point for media activity state. MediaSession
 * callbacks, the upload worker and unenrollment all mutate the same durable
 * outbox, so every read-modify-write is serialized and persisted here.
 */
class MediaActivityRuntime internal constructor(
    private val persistence: MediaActivityPersistence,
    private val elapsedClock: () -> Long = { SystemClock.elapsedRealtime() },
    private val wallClock: () -> Long = { System.currentTimeMillis() },
    private val debugLog: (String) -> Unit = {},
) {
    private val mutex = Mutex()
    private var machine: MediaActivityStateMachine? = null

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

    suspend fun hasPendingUploads(): Boolean = mutex.withLock { loaded().hasPendingUploads() }

    suspend fun pendingUploads(limit: Int): List<MediaActivityRecord> =
        mutex.withLock { loaded().pendingUploads(limit) }

    suspend fun markUploaded(committedIds: Collection<String>): Boolean = mutex.withLock {
        val restored = loaded()
        val changed = restored.markUploaded(committedIds)
        if (changed) persistence.save(restored.snapshot())
        changed
    }

    suspend fun removeActivities(activityIds: Collection<String>) {
        if (activityIds.isEmpty()) return
        mutex.withLock {
            val restored = loaded()
            restored.removeActivities(activityIds)
            persistence.save(restored.snapshot())
        }
    }

    suspend fun clear() {
        mutex.withLock {
            persistence.clear()
            machine = null
        }
    }

    private suspend fun mutate(block: (MediaActivityStateMachine) -> Unit) {
        mutex.withLock {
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
                instance ?: MediaActivityRuntime(
                    MediaActivityStore(context.applicationContext),
                    debugLog = { Log.d("MediaActivity", it) },
                ).also { instance = it }
            }
    }
}