package com.vidi.android.worker

import java.util.UUID
import kotlinx.serialization.Serializable

/** Logical Media Activity shorter than this is never uploaded. */
const val MEDIA_ACTIVITY_MIN_PLAYING_MS = 10_000L

/** Crash-safety checkpoint cadence while at least one session is PLAYING. */
const val MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS = 30_000L

const val MEDIA_ACTIVITY_MAX_TEXT_CODE_POINTS = 256

/**
 * Largest number of intervals sent for one activity in a single request.
 * Must match Core's `mediaActivityMaxIntervals`; intervals beyond this are
 * chunked into later requests, never dropped.
 */
const val MEDIA_ACTIVITY_MAX_INTERVALS_PER_REQUEST = 400
const val MEDIA_ACTIVITY_LOCAL_RETENTION_MS = 30L * 24 * 60 * 60 * 1000

@Serializable
data class MediaActivityIntervalRecord(
    val client_interval_id: String,
    val started_at_ms: Long,
    val ended_at_ms: Long,
    val played_ms: Long,
    val end_reason: String,
    // Per-interval acknowledgement: a batch may persist a subset of a logical
    // activity's intervals, so only acknowledged intervals may be discarded.
    val uploaded: Boolean = false,
)

@Serializable
data class MediaActivityRecord(
    val client_activity_id: String,
    val package_name: String,
    val app_name: String,
    val title: String? = null,
    val creator: String? = null,
    val subtitle: String? = null,
    val media_duration_ms: Long? = null,
    val first_started_at_ms: Long,
    val last_ended_at_ms: Long,
    val observed_playing_ms: Long,
    val intervals: List<MediaActivityIntervalRecord> = emptyList(),
    // Persistently rejected by a batch-level failure: retained locally (never
    // silently deleted) but excluded from upload so it cannot block later data.
    val quarantined: Boolean = false,
)

@Serializable
data class MediaSessionCheckpoint(
    val session_key: String,
    val package_name: String,
    val app_name: String,
    val client_activity_id: String,
    val client_interval_id: String,
    val started_at_ms: Long,
    val played_ms: Long,
    val title: String? = null,
    val creator: String? = null,
    val subtitle: String? = null,
    val media_duration_ms: Long? = null,
)

@Serializable
data class MediaActivityStoreState(
    val activities: List<MediaActivityRecord> = emptyList(),
    val merge_tail_activity_id: String? = null,
    val active_sessions: List<MediaSessionCheckpoint> = emptyList(),
    // Enrollment generation that produced this outbox; null on empty state.
    val enrollment_generation: String? = null,
    // Stable monotonic-to-wall projection so process recreation cannot
    // manufacture or remove time across wall-clock corrections.
    val timebase: MediaTimebaseState? = null,
)

data class MediaMetadataFields(
    val title: String? = null,
    val creator: String? = null,
    val subtitle: String? = null,
    val durationMs: Long? = null,
)

private data class MediaSessionRuntime(
    val key: String,
    val packageName: String,
    val appName: String,
    var title: String?,
    var creator: String?,
    var subtitle: String?,
    var durationMs: Long?,
    var playing: Boolean = false,
    var activityId: String? = null,
    var intervalId: String? = null,
    var intervalStartedAtMs: Long? = null,
    var intervalPlayedMs: Long = 0L,
    var elapsedAnchorMs: Long? = null,
)

/**
 * Pure MediaSession playback accounting. Only STATE_PLAYING wall-clock time is
 * counted (via monotonic elapsed-time deltas), and logical activities merge by
 * package + exact trimmed title across the device-wide merge tail.
 */
class MediaActivityStateMachine(
    initialState: MediaActivityStoreState = MediaActivityStoreState(),
    private val thresholdMs: Long = MEDIA_ACTIVITY_MIN_PLAYING_MS,
    private val localRetentionMs: Long = MEDIA_ACTIVITY_LOCAL_RETENTION_MS,
    private val idFactory: () -> String = { UUID.randomUUID().toString() },
    private val debugLog: (String) -> Unit = {},
) {
    private val activities = LinkedHashMap<String, MediaActivityRecord>()
    private var mergeTailId: String? = initialState.merge_tail_activity_id
    private val sessions = LinkedHashMap<String, MediaSessionRuntime>()
    private val persistedCheckpoints = initialState.active_sessions
    private var recoveryComplete = false

    init {
        for (activity in initialState.activities) {
            activities[activity.client_activity_id] = activity
        }
        if (mergeTailId != null && activities[mergeTailId] == null) {
            mergeTailId = null
        }
    }

    /**
     * Finalizes playback that was interrupted by process death at the last
     * persisted checkpoint. Playback is never assumed to have continued, so
     * recovery can only undercount by at most one checkpoint interval.
     */
    fun recover(): List<String> {
        if (recoveryComplete) return emptyList()
        recoveryComplete = true
        val recovered = mutableListOf<String>()
        for (checkpoint in persistedCheckpoints) {
            val played = checkpoint.played_ms.coerceAtLeast(0L)
            val startedAt = checkpoint.started_at_ms
            val endedAt = (startedAt + played).let { if (it <= startedAt) startedAt + 1 else it }
            val activity = activities[checkpoint.client_activity_id] ?: MediaActivityRecord(
                client_activity_id = checkpoint.client_activity_id,
                package_name = checkpoint.package_name,
                app_name = checkpoint.app_name,
                title = checkpoint.title,
                creator = checkpoint.creator,
                subtitle = checkpoint.subtitle,
                media_duration_ms = checkpoint.media_duration_ms,
                first_started_at_ms = startedAt,
                last_ended_at_ms = endedAt,
                observed_playing_ms = 0L,
            )
            activities[activity.client_activity_id] = activity.withInterval(
                MediaActivityIntervalRecord(
                    client_interval_id = checkpoint.client_interval_id,
                    started_at_ms = startedAt,
                    ended_at_ms = endedAt,
                    played_ms = played,
                    end_reason = "checkpoint_recovered",
                )
            )
            recovered += checkpoint.client_activity_id
            debugLog("recovered activity=${checkpoint.client_activity_id} played=${played}ms")
        }
        pruneActivities()
        return recovered
    }

    fun onSessionAdded(
        sessionKey: String,
        packageName: String,
        appName: String,
        metadata: MediaMetadataFields,
        playing: Boolean,
        nowElapsedMs: Long,
        nowWallMs: Long,
    ) {
        val existing = sessions[sessionKey]
        if (existing != null) {
            onMetadataChanged(sessionKey, metadata, nowElapsedMs, nowWallMs)
            onPlaybackChanged(sessionKey, playing, "session_updated", nowElapsedMs, nowWallMs)
            return
        }
        val session = MediaSessionRuntime(
            key = sessionKey,
            packageName = packageName,
            appName = appName,
            title = metadata.title,
            creator = metadata.creator,
            subtitle = metadata.subtitle,
            durationMs = metadata.durationMs,
        )
        sessions[sessionKey] = session
        if (playing) startPlayback(session, nowElapsedMs, nowWallMs)
    }

    fun onPlaybackChanged(
        sessionKey: String,
        playing: Boolean,
        endReason: String,
        nowElapsedMs: Long,
        nowWallMs: Long,
    ) {
        val session = sessions[sessionKey] ?: return
        if (playing) {
            if (session.playing) {
                session.accumulate(nowElapsedMs)
            } else {
                startPlayback(session, nowElapsedMs, nowWallMs)
            }
            return
        }
        if (session.playing) {
            closeInterval(session, endReason, nowElapsedMs)
        }
    }

    fun onMetadataChanged(
        sessionKey: String,
        metadata: MediaMetadataFields,
        nowElapsedMs: Long,
        nowWallMs: Long,
    ) {
        val session = sessions[sessionKey] ?: return
        val incomingTitle = metadata.title
        if (session.playing &&
            incomingTitle != null &&
            session.title != null &&
            incomingTitle != session.title
        ) {
            // A real title change while PLAYING ends the current interval at
            // the metadata-change instant and starts the new item at the same
            // instant. Blank updates never reach this branch.
            closeInterval(session, "metadata_changed", nowElapsedMs)
            session.title = incomingTitle
            session.applyMetadataFields(metadata)
            startPlayback(session, nowElapsedMs, nowWallMs)
            return
        }
        if (incomingTitle != null) session.title = incomingTitle
        session.applyMetadataFields(metadata)
        if (session.playing) {
            // Enrichment during uninterrupted playback: fill the known title
            // or missing creator/subtitle/duration without splitting.
            applyMetadataToActivity(session)
        }
    }

    fun onSessionRemoved(
        sessionKey: String,
        nowElapsedMs: Long,
        nowWallMs: Long,
    ) {
        val session = sessions.remove(sessionKey) ?: return
        if (session.playing) {
            closeInterval(session, "session_removed", nowElapsedMs)
        }
    }

    fun checkpoint(nowElapsedMs: Long, nowWallMs: Long) {
        for (session in sessions.values) {
            if (session.playing) session.accumulate(nowElapsedMs)
        }
        pruneExpired(nowWallMs)
    }

    /**
     * Removes intervals past the normal activity retention horizon from every
     * record, including the merge tail, and recomputes the retained aggregate.
     * Merge identity (package + exact title) survives with zero intervals so the
     * no-time-limit merge rule still works, while expired playback can never
     * satisfy the 10-second threshold.
     */
    fun pruneExpired(nowWallMs: Long): Boolean {
        val cutoff = nowWallMs - localRetentionMs
        var changed = false
        for ((activityId, activity) in activities) {
            val retained = activity.intervals.filter { it.ended_at_ms >= cutoff }
            if (retained.size == activity.intervals.size) continue
            activities[activityId] = activity.recomputeFromIntervals(retained)
            changed = true
            debugLog("expired intervals pruned activity=$activityId removed=${activity.intervals.size - retained.size}")
        }
        pruneActivities(nowWallMs)
        return changed
    }

    fun quarantineActivities(activityIds: Collection<String>) {
        if (activityIds.isEmpty()) return
        val ids = activityIds.toHashSet()
        for (id in ids) {
            val current = activities[id] ?: continue
            if (!current.quarantined) {
                activities[id] = current.copy(quarantined = true)
                debugLog("quarantined activity=$id")
            }
        }
    }

    fun hasPlayingSessions(): Boolean = sessions.values.any { it.playing }

    fun hasPendingUploads(): Boolean =
        activities.values.any { it.isUploadable() }

    fun pendingUploads(limit: Int): List<MediaActivityRecord> = activities.values
        .filter { it.isUploadable() }
        .sortedBy { it.first_started_at_ms }
        .take(limit)

    fun markUploaded(committedIntervalIds: Collection<String>): Boolean {
        if (committedIntervalIds.isEmpty()) return false
        val committed = committedIntervalIds.toHashSet()
        var changed = false
        for ((activityId, activity) in activities) {
            var activityChanged = false
            val updatedIntervals = activity.intervals.map { interval ->
                if (!interval.uploaded && interval.client_interval_id in committed) {
                    activityChanged = true
                    interval.copy(uploaded = true)
                } else {
                    interval
                }
            }
            if (activityChanged) {
                activities[activityId] = activity.copy(intervals = updatedIntervals)
                changed = true
            }
        }
        if (changed) pruneActivities()
        return changed
    }

    /**
     * Drops intervals the server permanently rejected and recomputes the parent
     * from the remaining intervals. Rejected intervals can never be accepted, so
     * they must not block later activity.
     */
    fun removeIntervals(clientIntervalIds: Collection<String>) {
        if (clientIntervalIds.isEmpty()) return
        val rejected = clientIntervalIds.toHashSet()
        var changed = false
        for ((activityId, activity) in activities) {
            val remaining = activity.intervals.filterNot { it.client_interval_id in rejected }
            if (remaining.size == activity.intervals.size) continue
            activities[activityId] = activity.copy(
                intervals = remaining,
                observed_playing_ms = remaining.sumOf { it.played_ms },
                first_started_at_ms = remaining.minOfOrNull { it.started_at_ms }
                    ?: activity.first_started_at_ms,
                last_ended_at_ms = remaining.maxOfOrNull { it.ended_at_ms }
                    ?: activity.last_ended_at_ms,
            )
            changed = true
        }
        if (changed) pruneActivities()
    }

    fun removeActivities(activityIds: Collection<String>) {
        var removedTail = false
        for (id in activityIds) {
            activities.remove(id) ?: continue
            if (id == mergeTailId) removedTail = true
        }
        if (removedTail) {
            mergeTailId = activities.keys.lastOrNull()
        }
    }

    fun snapshot(): MediaActivityStoreState = MediaActivityStoreState(
        activities = activities.values.toList(),
        merge_tail_activity_id = mergeTailId,
        active_sessions = sessions.values
            .filter { it.playing }
            .mapNotNull { session ->
                val activityId = session.activityId ?: return@mapNotNull null
                val intervalId = session.intervalId ?: return@mapNotNull null
                val startedAt = session.intervalStartedAtMs ?: return@mapNotNull null
                MediaSessionCheckpoint(
                    session_key = session.key,
                    package_name = session.packageName,
                    app_name = session.appName,
                    client_activity_id = activityId,
                    client_interval_id = intervalId,
                    started_at_ms = startedAt,
                    played_ms = session.intervalPlayedMs,
                    title = session.title,
                    creator = session.creator,
                    subtitle = session.subtitle,
                    media_duration_ms = session.durationMs,
                )
            },
    )

    fun activity(activityId: String): MediaActivityRecord? = activities[activityId]

    private fun startPlayback(
        session: MediaSessionRuntime,
        nowElapsedMs: Long,
        nowWallMs: Long,
    ) {
        session.playing = true
        session.elapsedAnchorMs = nowElapsedMs
        session.intervalPlayedMs = 0L
        session.intervalId = idFactory()
        session.intervalStartedAtMs = nowWallMs
        val effectiveTitle = session.title
        val tail = mergeTailId?.let(activities::get)
        val merges = tail != null &&
            tail.package_name == session.packageName &&
            effectiveTitle != null &&
            tail.title == effectiveTitle
        val activity = if (merges) {
            requireNotNull(tail)
        } else {
            createActivity(session, effectiveTitle, nowWallMs)
        }
        session.activityId = activity.client_activity_id
        applyMetadataToActivity(session)
        if (merges) {
            debugLog("merged activity=${activity.client_activity_id} package=${session.packageName}")
        } else {
            pruneActivities()
        }
    }

    private fun createActivity(
        session: MediaSessionRuntime,
        title: String?,
        nowWallMs: Long,
    ): MediaActivityRecord {
        val activity = MediaActivityRecord(
            client_activity_id = idFactory(),
            package_name = session.packageName,
            app_name = session.appName,
            title = title,
            creator = session.creator,
            subtitle = session.subtitle,
            media_duration_ms = session.durationMs,
            first_started_at_ms = nowWallMs,
            last_ended_at_ms = nowWallMs,
            observed_playing_ms = 0L,
        )
        activities[activity.client_activity_id] = activity
        mergeTailId = activity.client_activity_id
        debugLog("activity started=${activity.client_activity_id} package=${session.packageName}")
        return activity
    }

    private fun closeInterval(
        session: MediaSessionRuntime,
        reason: String,
        nowElapsedMs: Long,
    ) {
        if (!session.playing) return
        session.accumulate(nowElapsedMs)
        session.playing = false
        val activityId = session.activityId
        val intervalId = session.intervalId
        val startedAt = session.intervalStartedAtMs
        val played = session.intervalPlayedMs
        session.elapsedAnchorMs = null
        session.intervalId = null
        session.intervalStartedAtMs = null
        session.intervalPlayedMs = 0L
        if (activityId == null || intervalId == null || startedAt == null) return
        val current = activities[activityId] ?: return
        // The effective span always matches the monotonic PLAYING duration, so
        // a wall-clock jump can never add or remove reported Media Time while
        // the interval still clips correctly against wall-clock ranges.
        val endedAt = startedAt + maxOf(played, 1L)
        activities[activityId] = current.withInterval(
            MediaActivityIntervalRecord(
                client_interval_id = intervalId,
                started_at_ms = startedAt,
                ended_at_ms = endedAt,
                played_ms = played,
                end_reason = reason,
            )
        )
        debugLog("interval closed activity=$activityId played=${played}ms reason=$reason")
    }

    private fun applyMetadataToActivity(session: MediaSessionRuntime) {
        val activityId = session.activityId ?: return
        val current = activities[activityId] ?: return
        activities[activityId] = current.copy(
            title = current.title ?: session.title,
            creator = current.creator ?: session.creator,
            subtitle = current.subtitle ?: session.subtitle,
            media_duration_ms = current.media_duration_ms ?: session.durationMs,
        )
    }

    /**
     * A different logical item becoming the merge tail finalizes earlier
     * sub-threshold or already-acked records: neither can ever merge again.
     */
    private fun pruneActivities(nowWallMs: Long = Long.MAX_VALUE) {
        val openActivityIds = sessions.values
            .filter { it.playing }
            .mapNotNull { it.activityId }
            .toSet()
        // Unsynced valid telemetry is never discarded by a count limit: only
        // sub-threshold records, fully acknowledged records that can no longer
        // merge (non-tail), and data past the normal activity retention leave.
        val removable = activities.values.filter { activity ->
            activity.client_activity_id != mergeTailId &&
                activity.client_activity_id !in openActivityIds &&
                (
                    activity.observed_playing_ms < thresholdMs ||
                        activity.intervals.all { it.uploaded } ||
                        (nowWallMs != Long.MAX_VALUE &&
                            activity.last_ended_at_ms < nowWallMs - localRetentionMs)
                    )
        }.map { it.client_activity_id }
        for (id in removable) {
            debugLog("discarded activity=$id")
            activities.remove(id)
        }
    }

    private fun MediaActivityRecord.isUploadable(): Boolean =
        !quarantined &&
            observed_playing_ms >= thresholdMs &&
            intervals.any { !it.uploaded }

    private fun MediaActivityRecord.recomputeFromIntervals(
        retained: List<MediaActivityIntervalRecord>,
    ): MediaActivityRecord = copy(
        intervals = retained,
        observed_playing_ms = retained.sumOf { it.played_ms },
        first_started_at_ms = retained.minOfOrNull { it.started_at_ms } ?: first_started_at_ms,
        last_ended_at_ms = retained.maxOfOrNull { it.ended_at_ms } ?: last_ended_at_ms,
    )

    private fun MediaActivityRecord.withInterval(
        interval: MediaActivityIntervalRecord,
    ): MediaActivityRecord = copy(
        first_started_at_ms = minOf(first_started_at_ms, interval.started_at_ms),
        last_ended_at_ms = maxOf(last_ended_at_ms, interval.ended_at_ms),
        observed_playing_ms = observed_playing_ms + interval.played_ms,
        intervals = intervals + interval,
    )

    private fun MediaSessionRuntime.accumulate(nowElapsedMs: Long) {
        val anchor = elapsedAnchorMs ?: nowElapsedMs
        if (nowElapsedMs > anchor) {
            intervalPlayedMs += nowElapsedMs - anchor
        }
        elapsedAnchorMs = nowElapsedMs
    }

    private fun MediaSessionRuntime.applyMetadataFields(metadata: MediaMetadataFields) {
        if (metadata.creator != null) creator = metadata.creator
        if (metadata.subtitle != null) subtitle = metadata.subtitle
        if (metadata.durationMs != null) durationMs = metadata.durationMs
    }
}