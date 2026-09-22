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
    private val bootIdProvider: () -> Long = { 0L },
    private val assets: MediaAssetStore? = null,
) {
    private val mutex = Mutex()
    private var machine: MediaActivityStateMachine? = null
    private var machineGeneration: String? = null
    @Volatile internal var assetObservationEpoch: Long = 0L
        private set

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
            val bootId = currentBootId()
            if (anchor.bootId != bootId) return@withLock
            val elapsed = elapsedClock()
            if (elapsed < anchor.elapsedRealtimeMillis) return@withLock
            if (restored.reprojectIntervals(
                    projector(anchor, elapsed),
                    TrustedMediaProjection.project(anchor, elapsed),
                    bootId,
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
    private fun currentBootId(): Long = bootIdProvider()

    /**
     * A cached anchor is usable only when it belongs to the current boot and
     * the current boot's elapsed clock has already passed it. A persisted
     * anchor from a previous boot is never valid, regardless of numeric
     * elapsed values.
     */
    private fun validAnchor(): TrustedPolicyClock.Anchor? {
        val anchor = trustedAnchor ?: return null
        if (anchor.bootId != currentBootId()) return null
        return if (elapsedClock() >= anchor.elapsedRealtimeMillis) anchor else null
    }

    private suspend fun loaded(identity: EnrollmentIdentity): MediaActivityStateMachine {
        val generation = identity.generation
        runCatching { assets?.activate(generation) }
        machine?.let { current ->
            if (machineGeneration == generation) return current
            // Enrollment changed inside the process: never attribute in-memory
            // state to the new enrollment.
            assetObservationEpoch++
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

        val restored = MediaActivityStateMachine(
            state,
            bootIdProvider = ::currentBootId,
            debugLog = debugLog,
        )
        restored.recover()
        val bootId = currentBootId()
        var trustedNow: Long? = null
        if (anchor != null) {
            val elapsed = elapsedClock()
            trustedNow = TrustedMediaProjection.project(anchor, elapsed)
            restored.reprojectIntervals(
                projector(anchor, elapsed),
                trustedNow,
                bootId,
            )
        }
        // Untrusted intervals never upload; same-boot untrusted age is measured
        // monotonically and trusted intervals use trusted UTC retention.
        restored.pruneExpired(trustedNow, elapsedClock(), bootId)
        machine = restored
        machineGeneration = generation
        persist(restored, generation)
        return restored
    }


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
    ) = mutate { restored, elapsed, wall, trustedNow ->
        restored.onSessionAdded(sessionKey, packageName, appName, metadata, playing, elapsed, wall, trustedNow != null)
    }

    suspend fun onPlaybackChanged(sessionKey: String, playing: Boolean, endReason: String) =
        mutate { restored, elapsed, wall, trustedNow ->
            restored.onPlaybackChanged(sessionKey, playing, endReason, elapsed, wall, trustedNow != null)
        }

    suspend fun onMetadataChanged(sessionKey: String, metadata: MediaMetadataFields) =
        mutate { restored, elapsed, wall, trustedNow ->
            restored.onMetadataChanged(sessionKey, metadata, elapsed, wall, trustedNow != null)
        }

    internal suspend fun enrichAssets(
        identity: EnrollmentIdentity, key: String, title: String?,
        artwork: NormalizedMediaAsset?, icon: NormalizedMediaAsset?,
        observationEpoch: Long? = null,
    ) = mutex.withLock {
        if (enrollmentSource.current() != identity) return@withLock
        val restored = loaded(identity)
        if (observationEpoch != null && observationEpoch != assetObservationEpoch) return@withLock
        if (artwork == null && icon == null) return@withLock
        val artworkHash = runCatching { artwork?.let { assets?.put(it) } }.getOrNull()
        val iconHash = runCatching { icon?.let { assets?.put(it) } }.getOrNull()
        restored.enrichAssets(key, title, artworkHash, iconHash)
        persist(restored, identity.generation)
    }

    internal suspend fun acknowledge(
        prepared: PreparedMediaActivityUpload,
        result: com.vidi.android.data.api.MediaActivityIngestResult,
    ) = mutex.withLock {
        if (enrollmentSource.current() != prepared.enrollment) return@withLock
        val restored = loaded(prepared.enrollment)
        val committed = prepared.chunks.filter { it.activity.client_activity_id in result.committed_activity_ids }
        // Eligibility is durable before interval acknowledgement; a crash can
        // only cause an idempotent activity retry, never lose the image retry.
        runCatching {
            assets?.eligible(committed.flatMap { listOfNotNull(it.activity.artwork_sha256, it.activity.app_icon_sha256) })
        }
        val safeIds = prepared.chunks.filter {
            val current = restored.activity(it.activity.client_activity_id)
            current?.artwork_sha256 == it.activity.artwork_sha256 && current?.app_icon_sha256 == it.activity.app_icon_sha256
        }.flatMap { it.intervals }.map { it.client_interval_id }.toSet()
        restored.markUploaded(result.committed_interval_ids.filter { it in safeIds })
        restored.removeIntervals(result.rejected_interval_ids)
        restored.removeActivities(result.rejected_activity_ids)
        persist(restored, prepared.enrollment.generation)
    }

    internal suspend fun pendingAssets(identity: EnrollmentIdentity): List<String> = mutex.withLock {
        if (enrollmentSource.current() != identity) return@withLock emptyList()
        loaded(identity)
        runCatching { assets?.pending().orEmpty() }.getOrDefault(emptyList())
    }

    internal suspend fun readAsset(identity: EnrollmentIdentity, hash: String): NormalizedMediaAsset? = mutex.withLock {
        if (enrollmentSource.current() != identity) return@withLock null
        loaded(identity)
        runCatching { assets?.read(hash) }.getOrNull()
    }

    internal suspend fun finishAsset(identity: EnrollmentIdentity, hash: String, success: Boolean) = mutex.withLock {
        if (enrollmentSource.current() == identity) runCatching { assets?.finish(hash, success) }
        Unit
    }

    suspend fun onSessionRemoved(sessionKey: String) =
        mutate { restored, elapsed, wall, trustedNow ->
            restored.onSessionRemoved(sessionKey, elapsed, wall, trustedNow != null)
        }

    suspend fun checkpoint() = mutate { restored, elapsed, _, trustedNow ->
        restored.checkpoint(elapsed, trustedNow, currentBootId())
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
        val elapsed = elapsedClock()
        val bootId = currentBootId()
        var changed = false
        var trustedNow: Long? = null
        if (anchor != null) {
            // A new anchor may have arrived since the last inspection; keep the
            // whole local timeline on one mapping.
            trustedNow = TrustedMediaProjection.project(anchor, elapsed)
            changed = restored.reprojectIntervals(
                projector(anchor, elapsed),
                trustedNow,
                bootId,
            )
        }
        if (restored.pruneExpired(trustedNow, elapsed, bootId)) {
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
            runCatching { assets?.clear() }
            assetObservationEpoch++
            machine = null
            machineGeneration = null
            trustedAnchor = null
            anchorLoaded = false
        }
    }

    private suspend fun mutate(
        block: (MediaActivityStateMachine, Long, Long, Long?) -> Unit,
    ) {
        mutex.withLock {
            val identity = enrollmentSource.current() ?: return@withLock
            val restored = loaded(identity)
            val elapsed = elapsedClock()
            val trustedNow = validAnchor()?.let { TrustedMediaProjection.project(it, elapsed) }
            val wall = trustedNow ?: wallClock()
            block(restored, elapsed, wall, trustedNow)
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
                    val bootIdProvider = SystemBootIdProvider(context.applicationContext)
                    MediaActivityRuntime(
                        MediaActivityStore(context.applicationContext),
                        assets = MediaAssetStore(java.io.File(context.filesDir, "media_activity_assets")),
                        debugLog = { Log.d("MediaActivity", it) },
                        enrollmentSource = DeviceStoreEnrollmentSource(deviceStore),
                        trustedAnchorSource = DeviceStoreTrustedAnchorSource(deviceStore),
                        bootIdProvider = { bootIdProvider.current() },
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