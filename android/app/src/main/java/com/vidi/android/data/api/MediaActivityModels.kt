package com.vidi.android.data.api

import kotlinx.serialization.Serializable

@Serializable
data class MediaActivityIntervalBody(
    val client_interval_id: String,
    val started_at: String,
    val ended_at: String,
    val played_ms: Long,
    val end_reason: String,
)

@Serializable
data class MediaActivityBody(
    val client_activity_id: String,
    val package_name: String,
    val app_name: String,
    val title: String? = null,
    val creator: String? = null,
    val subtitle: String? = null,
    val artwork_sha256: String? = null,
    val app_icon_sha256: String? = null,
    val media_duration_ms: Long? = null,
    val first_started_at: String,
    val last_ended_at: String,
    val observed_playing_ms: Long,
    val intervals: List<MediaActivityIntervalBody> = emptyList(),
)

@Serializable
data class MediaActivityCheckinBody(
    val activities: List<MediaActivityBody> = emptyList(),
)

@Serializable
data class MediaActivityIngestResult(
    val committed_activity_ids: List<String> = emptyList(),
    val rejected_activity_ids: List<String> = emptyList(),
    val committed_interval_ids: List<String> = emptyList(),
    val rejected_interval_ids: List<String> = emptyList(),
)