package com.vidi.android.worker

import java.util.UUID
import kotlinx.serialization.Serializable

/** Logical Media Activity shorter than this is never uploaded. */
const val MEDIA_ACTIVITY_MIN_PLAYING_MS = 10_000L

/** Crash-safety checkpoint cadence while at least one session is PLAYING. */
const val MEDIA_ACTIVITY_CHECKPOINT_INTERVAL_MS = 30_000L

/**
 * A continuously PLAYING segment is rolled into a new internal interval at
 * this boundary. This keeps uploads flowing during very long sessions and
 * bounds every interval well below any defensive server cap. It never creates
 * a new logical activity.
 */
const val MEDIA_ACTIVITY_MAX_INTERVAL_SEGMENT_MS = 60L * 60L * 1000L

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
    // Interval-scoped upload quarantine for an unexplained permanent failure.
    // The merge identity and later intervals are never poisoned.
    val upload_quarantined: Boolean = false,
    // Monotonic coordinate used to project this interval onto the trusted
    // server-time anchor. Null for legacy records only.
    val started_elapsed_ms: Long? = null,
    // True once started_at_ms/ended_at_ms are projected from a trusted anchor
    // in the same boot. Untrusted intervals never upload.
    val wall_trusted: Boolean = false,
    // Android boot that produced started_elapsed_ms.
    val boot_id: Long = 0,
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
    val artwork_sha256: String? = null,
    val app_icon_sha256: String? = null,
    val first_started_at_ms: Long,
    val last_ended_at_ms: Long,
    val observed_playing_ms: Long,
    val intervals: List<MediaActivityIntervalRecord> = emptyList(),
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
    val artwork_sha256: String? = null,
    val app_icon_sha256: String? = null,
    val started_elapsed_ms: Long? = null,
    val wall_trusted: Boolean = false,
    val boot_id: Long = 0,
)

@Serializable
data class MediaActivityStoreState(
    val activities: List<MediaActivityRecord> = emptyList(),
    val merge_tail_activity_id: String? = null,
    val active_sessions: List<MediaSessionCheckpoint> = emptyList(),
    // Server-generated enrollment generation that produced this outbox.
    val enrollment_generation: String? = null,
)

data class MediaMetadataFields(
    val title: String? = null,
    val creator: String? = null,
    val subtitle: String? = null,
    val durationMs: Long? = null,
    val artworkSha256: String? = null,
    val appIconSha256: String? = null,
)

private data class MediaSessionRuntime(
    val key: String,
    val packageName: String,
    val appName: String,
    var title: String?,
    var creator: String?,
    var subtitle: String?,
    var durationMs: Long?,
    var artworkSha256: String? = null,
    var appIconSha256: String? = null,
    var playing: Boolean = false,
    var activityId: String? = null,
    var intervalId: String? = null,
    var intervalStartedAtMs: Long? = null,
    var intervalStartedElapsedMs: Long? = null,
    var intervalWallTrusted: Boolean = true,
    var intervalBootId: Long = 0,
    var intervalPlayedMs: Long = 0L,
    var elapsedAnchorMs: Long? = null,
)

/**
 * Pure MediaSession playback accounting. Only STATE_PLAYING time is counted
 * via monotonic elapsed deltas; logical activities merge by package + exact
 * trimmed title across the device-wide merge tail.
 *
 * Interval wall timestamps are supplied by the runtime already projected onto
 * the trusted server-time anchor (or provisionally while no anchor exists).
 * The machine additionally tracks each interval's monotonic coordinate so the
 * runtime can re-project all intervals consistently when a trusted anchor
 * arrives, without the device wall clock ever affecting duration or overlap.
 */
class MediaActivityStateMachine(
    initialState: MediaActivityStoreState = MediaActivityStoreState(),
    private val thresholdMs: Long = MEDIA_ACTIVITY_MIN_PLAYING_MS,
    private val localRetentionMs: Long = MEDIA_ACTIVITY_LOCAL_RETENTION_MS,
    private val segmentMs: Long = MEDIA_ACTIVITY_MAX_INTERVAL_SEGMENT_MS,
    private val idFactory: () -> String = { UUID.randomUUID().toString() },
    private val bootIdProvider: () -> Long = { 0L },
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
            val endedAt = startedAt + maxOf(played, 1L)
            val activity = activities[checkpoint.client_activity_id] ?: MediaActivityRecord(
                client_activity_id = checkpoint.client_activity_id,
                package_name = checkpoint.package_name,
                app_name = checkpoint.app_name,
                title = checkpoint.title,
                creator = checkpoint.creator,
                subtitle = checkpoint.subtitle,
                media_duration_ms = checkpoint.media_duration_ms,
                artwork_sha256 = checkpoint.artwork_sha256,
                app_icon_sha256 = checkpoint.app_icon_sha256,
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
                    started_elapsed_ms = checkpoint.started_elapsed_ms,
                    wall_trusted = checkpoint.wall_trusted,
                    boot_id = checkpoint.boot_id,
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
        wallTrusted: Boolean = true,
    ) {
        val existing = sessions[sessionKey]
        if (existing != null) {
            onMetadataChanged(sessionKey, metadata, nowElapsedMs, nowWallMs, wallTrusted)
            onPlaybackChanged(sessionKey, playing, "session_updated", nowElapsedMs, nowWallMs, wallTrusted)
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
            artworkSha256 = metadata.artworkSha256?.takeIf { MEDIA_ASSET_HASH.matches(it) },
            appIconSha256 = metadata.appIconSha256?.takeIf { MEDIA_ASSET_HASH.matches(it) },
        )
        sessions[sessionKey] = session
        if (playing) startPlayback(session, nowElapsedMs, nowWallMs, wallTrusted)
    }

    fun onPlaybackChanged(
        sessionKey: String,
        playing: Boolean,
        endReason: String,
        nowElapsedMs: Long,
        nowWallMs: Long,
        wallTrusted: Boolean = true,
    ) {
        val session = sessions[sessionKey] ?: return
        if (playing) {
            if (session.playing) {
                session.accumulate(nowElapsedMs)
            } else {
                startPlayback(session, nowElapsedMs, nowWallMs, wallTrusted)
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
        wallTrusted: Boolean = true,
    ) {
        val session = sessions[sessionKey] ?: return
        val incomingTitle = metadata.title
        if (incomingTitle != null && session.title != null && incomingTitle != session.title) {
            // A new item: drop the previous item's details so they are never
            // attributed to it. Each update is a full snapshot, so a missing
            // creator here means this item has none yet, not "unchanged".
            session.artworkSha256 = null
            session.creator = null
            session.subtitle = null
            session.durationMs = null
        }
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
            startPlayback(session, nowElapsedMs, nowWallMs, wallTrusted)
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

    fun enrichAssets(sessionKey: String, expectedTitle: String?, artwork: String?, icon: String?) {
        val session = sessions[sessionKey] ?: return
        if (session.title != expectedTitle) return
        session.applyMetadataFields(MediaMetadataFields(artworkSha256 = artwork, appIconSha256 = icon))
        val activity = session.activityId?.let(activities::get) ?: return
        if (activity.title == session.title) applyMetadataToActivity(session)
    }

    fun onSessionRemoved(
        sessionKey: String,
        nowElapsedMs: Long,
        nowWallMs: Long,
        wallTrusted: Boolean = true,
    ) {
        val session = sessions.remove(sessionKey) ?: return
        if (session.playing) {
            closeInterval(session, "session_removed", nowElapsedMs)
        }
    }

    fun checkpoint(
        nowElapsedMs: Long,
        trustedNowMs: Long? = null,
        currentBootId: Long = bootIdProvider(),
    ) {
        for (session in sessions.values) {
            if (!session.playing) continue
            session.accumulate(nowElapsedMs)
            rollActiveSegments(session, nowElapsedMs)
        }
        pruneExpired(trustedNowMs, nowElapsedMs, currentBootId)
    }

    /**
     * Removes intervals past the normal activity retention horizon from every
     * record, including the merge tail, and recomputes the retained aggregate.
     * Merge identity (package + exact title) survives with zero intervals so the
     * no-time-limit merge rule still works, while expired playback can never
     * satisfy the 10-second threshold.
     */
    fun pruneExpired(
        trustedNowMs: Long? = null,
        nowElapsedMs: Long = -1L,
        currentBootId: Long = bootIdProvider(),
    ): Boolean {
        val trustedCutoff = trustedNowMs?.let { it - localRetentionMs }
        var changed = false
        for ((activityId, activity) in activities) {
            val retained = activity.intervals.filterNot { interval ->
                when {
                    interval.wall_trusted -> {
                        // Trusted UTC retention only, never the device wall clock.
                        trustedCutoff != null && interval.ended_at_ms < trustedCutoff
                    }

                    interval.boot_id == currentBootId && interval.started_elapsed_ms != null -> {
                        // Same-boot untrusted age is measured monotonically.
                        val endElapsed = interval.started_elapsed_ms + interval.played_ms
                        nowElapsedMs >= 0 && nowElapsedMs - endElapsed > localRetentionMs
                    }

                    else -> {
                        // Previous-boot untrusted data has no trustworthy UTC
                        // mapping and can never upload; drop it.
                        true
                    }
                }
            }
            if (retained.size == activity.intervals.size) continue
            activities[activityId] = activity.recomputeFromIntervals(retained)
            changed = true
            debugLog("expired intervals pruned activity=$activityId removed=${activity.intervals.size - retained.size}")
        }
        pruneActivities()
        return changed
    }

    /**
     * Re-projects every interval and open session onto a trusted UTC anchor.
     * [project] returns null for elapsed coordinates that cannot be projected
     * (for example a previous boot). Orphaned provisional intervals are then
     * shifted back so no poisoned future timestamp survives, preserving exact
     * durations and relative order.
     */
    fun reprojectIntervals(
        project: (Long) -> Long?,
        trustedNowMs: Long? = null,
        currentBootId: Long = bootIdProvider(),
    ): Boolean {
        var changed = false
        for ((activityId, activity) in activities) {
            var activityChanged = false
            val updated = activity.intervals.mapNotNull { interval ->
                val elapsed = interval.started_elapsed_ms
                if (elapsed != null && interval.boot_id == currentBootId) {
                    // Same boot: always re-project onto the latest anchor so the
                    // whole local timeline shares one consistent UTC mapping.
                    val projected = project(elapsed) ?: return@mapNotNull interval
                    val candidate = interval.copy(
                        started_at_ms = projected,
                        ended_at_ms = projected + maxOf(interval.played_ms, 1L),
                        wall_trusted = true,
                    )
                    if (candidate != interval) activityChanged = true
                    return@mapNotNull candidate
                }
                if (interval.wall_trusted) return@mapNotNull interval
                // Never fabricate a trusted UTC value for playback that was
                // never anchored before a reboot.
                activityChanged = true
                debugLog("discarded unanchored previous-boot interval activity=$activityId")
                null
            }
            if (activityChanged) {
                activities[activityId] = activity.recomputeFromIntervals(updated)
                changed = true
            }
        }
        for (session in sessions.values) {
            if (session.intervalBootId != currentBootId) continue
            val elapsed = session.intervalStartedElapsedMs ?: continue
            val projected = project(elapsed) ?: continue
            if (session.intervalStartedAtMs != projected || !session.intervalWallTrusted) {
                session.intervalStartedAtMs = projected
                session.intervalWallTrusted = true
                changed = true
            }
        }
        return changed
    }

    fun quarantineIntervals(clientIntervalIds: Collection<String>) {
        if (clientIntervalIds.isEmpty()) return
        val ids = clientIntervalIds.toHashSet()
        for ((activityId, activity) in activities) {
            var changed = false
            val updated = activity.intervals.map { interval ->
                if (!interval.upload_quarantined && interval.client_interval_id in ids) {
                    changed = true
                    interval.copy(upload_quarantined = true)
                } else {
                    interval
                }
            }
            if (changed) {
                activities[activityId] = activity.copy(intervals = updated)
                debugLog("quarantined intervals activity=$activityId count=${ids.size}")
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
            activities[activityId] = activity.recomputeFromIntervals(remaining)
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
                    artwork_sha256 = session.artworkSha256,
                    app_icon_sha256 = session.appIconSha256,
                    started_elapsed_ms = session.intervalStartedElapsedMs,
                    wall_trusted = session.intervalWallTrusted,
                    boot_id = session.intervalBootId,
                )
            },
    )

    fun activity(activityId: String): MediaActivityRecord? = activities[activityId]

    /**
     * Rolls an uninterrupted PLAYING session into bounded internal intervals at
     * [segmentMs] boundaries. The logical activity, title and package are
     * unchanged, segments are contiguous (no gap), and total duration is
     * exact. Rollover also makes ongoing playback uploadable without a pause.
     */
    private fun rollActiveSegments(session: MediaSessionRuntime, nowElapsedMs: Long) {
        while (session.playing && session.intervalPlayedMs >= segmentMs) {
            val activityId = session.activityId ?: return
            val intervalId = session.intervalId ?: return
            val startedAt = session.intervalStartedAtMs ?: return
            val startedElapsed = session.intervalStartedElapsedMs ?: return
            val current = activities[activityId] ?: return
            activities[activityId] = current.withInterval(
                MediaActivityIntervalRecord(
                    client_interval_id = intervalId,
                    started_at_ms = startedAt,
                    ended_at_ms = startedAt + segmentMs,
                    played_ms = segmentMs,
                    end_reason = "segment_rollover",
                    started_elapsed_ms = startedElapsed,
                    wall_trusted = session.intervalWallTrusted,
                    boot_id = session.intervalBootId,
                )
            )
            session.intervalId = idFactory()
            session.intervalStartedAtMs = startedAt + segmentMs
            session.intervalStartedElapsedMs = startedElapsed + segmentMs
            session.intervalPlayedMs -= segmentMs
            debugLog("segment rollover activity=$activityId elapsed=$nowElapsedMs")
        }
    }

    private fun startPlayback(
        session: MediaSessionRuntime,
        nowElapsedMs: Long,
        nowWallMs: Long,
        wallTrusted: Boolean,
    ) {
        session.playing = true
        session.elapsedAnchorMs = nowElapsedMs
        session.intervalPlayedMs = 0L
        session.intervalId = idFactory()
        session.intervalStartedAtMs = nowWallMs
        session.intervalStartedElapsedMs = nowElapsedMs
        session.intervalWallTrusted = wallTrusted
        session.intervalBootId = bootIdProvider()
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
        val startedElapsed = session.intervalStartedElapsedMs
        val wallTrusted = session.intervalWallTrusted
        val bootId = session.intervalBootId
        val played = session.intervalPlayedMs
        session.elapsedAnchorMs = null
        session.intervalId = null
        session.intervalStartedAtMs = null
        session.intervalStartedElapsedMs = null
        session.intervalWallTrusted = true
        session.intervalBootId = 0L
        session.intervalPlayedMs = 0L
        if (activityId == null || intervalId == null || startedAt == null) return
        val current = activities[activityId] ?: return
        // The effective span always matches the monotonic PLAYING duration.
        val endedAt = startedAt + maxOf(played, 1L)
        activities[activityId] = current.withInterval(
            MediaActivityIntervalRecord(
                client_interval_id = intervalId,
                started_at_ms = startedAt,
                ended_at_ms = endedAt,
                played_ms = played,
                end_reason = reason,
                started_elapsed_ms = startedElapsed,
                wall_trusted = wallTrusted,
                boot_id = bootId,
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
            artwork_sha256 = session.artworkSha256 ?: current.artwork_sha256,
            app_icon_sha256 = session.appIconSha256 ?: current.app_icon_sha256,
            // Re-send an acknowledged interval idempotently to persist late
            // image enrichment even after playback stopped.
            intervals = if ((session.artworkSha256 != null && session.artworkSha256 != current.artwork_sha256) ||
                (session.appIconSha256 != null && session.appIconSha256 != current.app_icon_sha256)) {
                current.intervals.map { if (it.uploaded) it.copy(uploaded = false) else it }
            } else current.intervals,
        )
    }

    /**
     * A different logical item becoming the merge tail finalizes earlier
     * sub-threshold or fully acknowledged records: neither can ever merge
     * again. Quarantined material is retained for diagnostics until the normal
     * retention horizon.
     */
    private fun pruneActivities() {
        val openActivityIds = sessions.values
            .filter { it.playing }
            .mapNotNull { it.activityId }
            .toSet()
        val removable = activities.values.filter { activity ->
            activity.client_activity_id != mergeTailId &&
                activity.client_activity_id !in openActivityIds &&
                (
                    activity.effectiveUploadDurationMs() < thresholdMs ||
                        (activity.intervals.isNotEmpty() &&
                            activity.intervals.all { it.uploaded })
                    )
        }.map { it.client_activity_id }
        for (id in removable) {
            debugLog("discarded activity=$id")
            activities.remove(id)
        }
    }

    /**
     * Duration that is actually represented or representable server-side:
     * already-acknowledged intervals plus trusted, non-quarantined intervals.
     * Quarantined and untrusted time never satisfies the 10-second threshold,
     * while already-uploaded time does (the server already has it).
     */
    private fun MediaActivityRecord.effectiveUploadDurationMs(): Long =
        intervals
            .filter { it.uploaded || (it.wall_trusted && !it.upload_quarantined) }
            .sumOf { it.played_ms }

    private fun MediaActivityRecord.isUploadable(): Boolean =
        effectiveUploadDurationMs() >= thresholdMs &&
            intervals.any { !it.uploaded && !it.upload_quarantined && it.wall_trusted }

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
        metadata.artworkSha256?.takeIf { MEDIA_ASSET_HASH.matches(it) }?.let { artworkSha256 = it }
        metadata.appIconSha256?.takeIf { MEDIA_ASSET_HASH.matches(it) }?.let { appIconSha256 = it }
        if (metadata.creator != null) creator = metadata.creator
        if (metadata.subtitle != null) subtitle = metadata.subtitle
        if (metadata.durationMs != null) durationMs = metadata.durationMs
    }
}