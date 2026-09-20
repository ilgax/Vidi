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
 * Two boundaries protect the data:
 *  - enrollment: the outbox is stamped with the server-generated enrollment
 *    generation and discarded when it no longer matches, so media from one
 *    enrollment can never be uploaded under another;
 *  - trust: interval coordinates are projected onto an authenticated Vidi
 *    server-time anchor, so the Android wall clock can never change duration,
 *    ordering or overlap. Untrusted intervals are retained locally but never
 *    uploaded until an anchor exists.
 */
class MediaActivityRuntime internal constructor(
    private val persistence: MediaActivityPersistence,
    private val elapsedClock: () -> Long = { SystemClock.elapsedRealtime() },
    private val wallClock: () -> Long = { System.currentTimeMillis() },
    private val debugLog: (String) -> Unit = {},
    private val enrollmentSource: MediaActivityEnrollmentSource = StaticEnrollmentSource(
        EnrollmentIdentity("test-token", "test-generation"),
    ),
    private val trustedAnchorSource: MediaTrustedAnchorSource = StaticTrustedAnchorSource(null),
) {
    private val mutex = Mutex()
    private var machine: MediaActivityStateMachine? = null
    private var machineGeneration: String? = null

    @Volatile
    private var trustedAnchor: TrustedPolicyClock.Anchor? = null
    private var anchorLoaded = false

    /** Emits enrollment transitions so the collector can resync live sessions. */
    val enrollment: Flow<Boolean> = enrollmentSource.active.distinctUntilChanged()

    internal suspend fun currentEnrollment(): EnrollmentIdentity? = enrollmentSource.current()

    /**
     * Accepts a freshly authenticated heartbeat anchor. All retained intervals
     * are re-projected onto it immediately so a single consistent UTC mapping
     * governs the whole local timeline.
     */
    internal suspend fun updateTrustedAnchor(anchor: TrustedPolicyClock.Anchor) {
        mutex.withLock {
            trustedAnchor = anchor
            anchorLoaded = true
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = machine ?: return@withLock
            val elapsed = elapsedClock()
            if (elapsed < anchor.elapsedRealtimeMillis) return@withLock
            if (restored.reprojectIntervals(
                    projector(anchor, elapsed),
                    TrustedMediaProjection.project(anchor, elapsed),
                )
            ) {
                persist(restored, identity.generation)
            }
        }
    }

    private suspend fun ensureAnchorLoaded() {
        if (anchorLoaded) return
        anchorLoaded = true
        trustedAnchor = trustedAnchorSource.current()
    }

    private fun projector(
        anchor: TrustedPolicyClock.Anchor,
        nowElapsedMs: Long,
    ): (Long) -> Long? = { elapsed ->
        // Projectable while the coordinate cannot be newer than the monotonic
        // clock. An elapsed value greater than now can only come from a
        // previous boot (elapsedRealtime reset); it is an orphan.
        if (elapsed <= nowElapsedMs) {
            TrustedMediaProjection.project(anchor, elapsed)
        } else {
            null
        }
    }

    /**
     * The cached anchor is only usable when the current boot's elapsed clock
     * has already passed it. A persisted anchor from a previous boot is
     * treated exactly like [TrustedPolicyClock]: unavailable until a fresh
     * authenticated heartbeat arrives.
     */
    private fun validAnchor(): TrustedPolicyClock.Anchor? {
        val anchor = trustedAnchor ?: return null
        return if (elapsedClock() >= anchor.elapsedRealtimeMillis) anchor else null
    }

    private fun trustedNow(anchor: TrustedPolicyClock.Anchor): Long? {
        val elapsed = elapsedClock()
        if (elapsed < anchor.elapsedRealtimeMillis) return null
        return TrustedMediaProjection.project(anchor, elapsed)
    }

    private suspend fun loaded(identity: EnrollmentIdentity): MediaActivityStateMachine {
        val generation = identity.generation
        machine?.let { current ->
            if (machineGeneration == generation) return current
            // Enrollment changed inside the process: never attribute in-memory
            // state to the new enrollment.
            machine = null
            machineGeneration = null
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
        ensureAnchorLoaded()
        val anchor = validAnchor()

        val restored = MediaActivityStateMachine(state, debugLog = debugLog)
        restored.recover()
        if (anchor != null) {
            val elapsed = elapsedClock()
            restored.reprojectIntervals(
                projector(anchor, elapsed),
                TrustedMediaProjection.project(anchor, elapsed),
            )
        }
        // Untrusted (no anchor yet) intervals keep their provisional values and
        // are never uploaded; retention still applies coarsely.
        restored.pruneExpired(trustedNowOrLocal(anchor))
        machine = restored
        machineGeneration = generation
        persist(restored, generation)
        return restored
    }

    private fun trustedNowOrLocal(anchor: TrustedPolicyClock.Anchor?): Long =
        anchor?.let { trustedNow(it) } ?: wallClock()

    private suspend fun persist(restored: MediaActivityStateMachine, generation: String) {
        persistence.save(
            restored.snapshot().copy(enrollment_generation = generation),
        )
    }

    suspend fun onSessionAdded(
        sessionKey: String,
        packageName: String,
        appName: String,
        metadata: MediaMetadataFields,
        playing: Boolean,
    ) = mutate { restored, elapsed, wall, trusted ->
        restored.onSessionAdded(sessionKey, packageName, appName, metadata, playing, elapsed, wall, trusted)
    }

    suspend fun onPlaybackChanged(sessionKey: String, playing: Boolean, endReason: String) =
        mutate { restored, elapsed, wall, trusted ->
            restored.onPlaybackChanged(sessionKey, playing, endReason, elapsed, wall, trusted)
        }

    suspend fun onMetadataChanged(sessionKey: String, metadata: MediaMetadataFields) =
        mutate { restored, elapsed, wall, trusted ->
            restored.onMetadataChanged(sessionKey, metadata, elapsed, wall, trusted)
        }

    suspend fun onSessionRemoved(sessionKey: String) =
        mutate { restored, elapsed, wall, trusted ->
            restored.onSessionRemoved(sessionKey, elapsed, wall, trusted)
        }

    suspend fun checkpoint() = mutate { restored, elapsed, wall, trusted ->
        restored.checkpoint(elapsed, wall, trusted)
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
        ensureAnchorLoaded()
        val anchor = validAnchor()
        var changed = false
        if (anchor != null) {
            // A new anchor may have arrived since the last inspection; keep the
            // whole local timeline on one mapping.
            val elapsed = elapsedClock()
            changed = restored.reprojectIntervals(
                projector(anchor, elapsed),
                TrustedMediaProjection.project(anchor, elapsed),
            )
        }
        if (restored.pruneExpired(trustedNowOrLocal(anchor))) {
            changed = true
        }
        if (changed) persist(restored, identity.generation)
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

    /** Quarantines only the failing intervals; merge identity is never poisoned. */
    suspend fun quarantineIntervals(clientIntervalIds: Collection<String>) {
        if (clientIntervalIds.isEmpty()) return
        mutex.withLock {
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = loaded(identity)
            restored.quarantineIntervals(clientIntervalIds)
            persist(restored, identity.generation)
        }
    }

    /** Authoritative unenrollment: terminal and never gated. */
    suspend fun clear() {
        mutex.withLock {
            persistence.clear()
            machine = null
            machineGeneration = null
            trustedAnchor = null
            anchorLoaded = false
        }
    }

    private suspend fun mutate(
        block: (MediaActivityStateMachine, Long, Long, Boolean) -> Unit,
    ) {
        mutex.withLock {
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = loaded(identity)
            val elapsed = elapsedClock()
            val projected = validAnchor()?.let { TrustedMediaProjection.project(it, elapsed) }
            val wall = projected ?: wallClock()
            block(restored, elapsed, wall, projected != null)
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
                        trustedAnchorSource = DeviceStoreTrustedAnchorSource(deviceStore),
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

internal class StaticTrustedAnchorSource(
    private val anchor: TrustedPolicyClock.Anchor?,
) : MediaTrustedAnchorSource {
    override suspend fun current(): TrustedPolicyClock.Anchor? = anchor
}