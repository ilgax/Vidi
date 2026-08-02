package com.vidi.android.data.local

import android.content.Context
import android.os.SystemClock
import android.provider.Settings
import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.edit
import androidx.datastore.preferences.core.longPreferencesKey
import androidx.datastore.preferences.core.stringPreferencesKey
import com.vidi.android.data.api.UserSwitchAck
import com.vidi.android.data.api.UserSwitchEvent
import java.time.Instant
import java.util.UUID
import kotlinx.coroutines.flow.first
import kotlinx.serialization.Serializable
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.Json

internal const val USER_SWITCH_SOURCE_BROADCAST = "broadcast"
internal const val USER_SWITCH_SOURCE_STATE_CHECK = "state_check"
internal const val USER_SWITCH_STATE_UNKNOWN = "unknown"
internal const val USER_SWITCH_STATE_FOREGROUND = "foreground"
internal const val USER_SWITCH_STATE_BACKGROUND = "background"
internal const val USER_SWITCH_QUEUE_CAP = 64
internal const val USER_SWITCH_UPLOAD_LIMIT = 10

internal interface UserSwitchClock {
    fun wallTimeMillis(): Long
    fun elapsedRealtimeMillis(): Long
    fun bootMarker(): String
}

internal class AndroidUserSwitchClock(context: Context) : UserSwitchClock {
    private val contentResolver = context.applicationContext.contentResolver
    private val fallbackMarker = "process-${UUID.randomUUID()}"

    override fun wallTimeMillis(): Long = System.currentTimeMillis()

    override fun elapsedRealtimeMillis(): Long = SystemClock.elapsedRealtime()

    override fun bootMarker(): String {
        val bootCount = runCatching {
            Settings.Global.getString(contentResolver, Settings.Global.BOOT_COUNT)
        }.getOrNull()
        return stableBootMarker(bootCount, fallbackMarker)
    }
}

internal object ProcessStableUserSwitchClock : UserSwitchClock {
    private val marker = "process-${UUID.randomUUID()}"

    override fun wallTimeMillis(): Long = System.currentTimeMillis()

    override fun elapsedRealtimeMillis(): Long = SystemClock.elapsedRealtime()

    override fun bootMarker(): String = marker
}

internal fun stableBootMarker(bootCount: String?, fallbackMarker: String): String =
    bootCount?.takeIf(String::isNotBlank)?.let { "boot-count:$it" } ?: fallbackMarker

internal data class UserSwitchUpload(
    val androidUserState: String,
    val events: List<StoredUserSwitchEvent>,
    val droppedCount: Long,
) {
    val wireEvents: List<UserSwitchEvent>
        get() = events.map(StoredUserSwitchEvent::toWire)
}

@Serializable
internal data class StoredUserSwitchEvent(
    val client_event_id: String,
    val background_at: String,
    val returned_at: String? = null,
    val duration_ms: Long? = null,
    val source: String,
    val background_elapsed_realtime_ms: Long? = null,
    val returned_elapsed_realtime_ms: Long? = null,
    val boot_marker: String? = null,
    val acknowledged: Boolean = false,
) {
    fun toWire(): UserSwitchEvent = UserSwitchEvent(
        client_event_id = client_event_id,
        background_at = background_at,
        returned_at = returned_at,
        duration_ms = duration_ms,
        source = source,
    )
}

private data class RecorderState(
    val androidUserState: String,
    val events: List<StoredUserSwitchEvent>,
    val droppedCount: Long,
)

private data class UserSwitchTime(
    val wallTimeMillis: Long,
    val elapsedRealtimeMillis: Long,
    val bootMarker: String,
) {
    val wallTimestamp: String
        get() = Instant.ofEpochMilli(wallTimeMillis).toString()
}

private data class AppendResult(
    val events: List<StoredUserSwitchEvent>,
    val droppedCount: Long,
)

internal class UserSwitchRecorder(
    private val dataStore: DataStore<Preferences>,
    private val clock: UserSwitchClock = ProcessStableUserSwitchClock,
) {
    private val json = Json { ignoreUnknownKeys = true }
    private val eventListSerializer = ListSerializer(StoredUserSwitchEvent.serializer())

    suspend fun recordBackground(source: String = USER_SWITCH_SOURCE_BROADCAST): Boolean {
        val now = clock.now()
        val eventId = UUID.randomUUID().toString()
        var changed = false

        dataStore.edit { prefs ->
            val current = readState(prefs)
            val openIndex = current.events.indexOfFirst { it.returned_at == null }
            if (openIndex >= 0) {
                if (current.androidUserState != USER_SWITCH_STATE_BACKGROUND) {
                    prefs[STATE] = USER_SWITCH_STATE_BACKGROUND
                    changed = true
                }
                return@edit
            }
            if (current.androidUserState == USER_SWITCH_STATE_BACKGROUND) return@edit

            val event = StoredUserSwitchEvent(
                client_event_id = eventId,
                background_at = now.wallTimestamp,
                source = source,
                background_elapsed_realtime_ms = now.elapsedRealtimeMillis,
                boot_marker = now.bootMarker,
            )
            val appended = appendEvent(current.events, event)
            writeState(
                prefs,
                RecorderState(
                    androidUserState = USER_SWITCH_STATE_BACKGROUND,
                    events = appended.events,
                    droppedCount = safeAdd(current.droppedCount, appended.droppedCount),
                ),
            )
            changed = true
        }
        return changed
    }

    suspend fun recordForeground(source: String = USER_SWITCH_SOURCE_BROADCAST): Boolean {
        val now = clock.now()
        var changed = false

        dataStore.edit { prefs ->
            val current = readState(prefs)
            val openIndex = current.events.indexOfFirst { it.returned_at == null }
            if (openIndex < 0) {
                if (current.androidUserState != USER_SWITCH_STATE_FOREGROUND) {
                    prefs[STATE] = USER_SWITCH_STATE_FOREGROUND
                    changed = true
                }
                return@edit
            }

            val openEvent = current.events[openIndex]
            val closedEvent = openEvent.copy(
                returned_at = now.wallTimestamp,
                duration_ms = durationMillis(openEvent, now),
                returned_elapsed_realtime_ms = now.elapsedRealtimeMillis,
                acknowledged = false,
            )
            val updatedEvents = current.events.toMutableList()
            updatedEvents[openIndex] = closedEvent
            writeState(
                prefs,
                current.copy(
                    androidUserState = USER_SWITCH_STATE_FOREGROUND,
                    events = updatedEvents,
                ),
            )
            changed = true
        }
        return changed
    }

    suspend fun reconcile(authoritativeForeground: Boolean): Boolean =
        if (authoritativeForeground) {
            recordForeground(USER_SWITCH_SOURCE_STATE_CHECK)
        } else {
            recordBackground(USER_SWITCH_SOURCE_STATE_CHECK)
        }

    suspend fun snapshotForUpload(limit: Int = USER_SWITCH_UPLOAD_LIMIT): UserSwitchUpload {
        val state = dataStore.data.first().let(::readState)
        return UserSwitchUpload(
            androidUserState = state.androidUserState,
            events = state.events
                .asSequence()
                .filterNot(StoredUserSwitchEvent::acknowledged)
                .take(limit.coerceAtLeast(0))
                .toList(),
            droppedCount = state.droppedCount,
        )
    }

    suspend fun acknowledge(upload: UserSwitchUpload, ack: UserSwitchAck): Boolean {
        if (ack.accepted_dropped_count < 0L) return false

        val uploadedById = upload.events.associateBy { it.client_event_id }
        val committedIds = ack.committed_event_ids.toSet()
        var changed = false

        dataStore.edit { prefs ->
            val current = readState(prefs)
            val updatedEvents = current.events.mapNotNull { currentEvent ->
                val uploadedEvent = uploadedById[currentEvent.client_event_id]
                if (uploadedEvent == null || currentEvent.client_event_id !in committedIds) {
                    return@mapNotNull currentEvent
                }

                if (uploadedEvent.returned_at == null) {
                    if (
                        currentEvent.returned_at == null &&
                        currentEvent.background_at == uploadedEvent.background_at
                    ) {
                        changed = true
                        currentEvent.copy(acknowledged = true)
                    } else {
                        currentEvent
                    }
                } else if (sameClosedVersion(currentEvent, uploadedEvent)) {
                    changed = true
                    null
                } else {
                    currentEvent
                }
            }

            val acceptedDropped = minOf(
                ack.accepted_dropped_count,
                upload.droppedCount,
                current.droppedCount,
            )
            val remainingDropped = current.droppedCount - acceptedDropped
            if (remainingDropped != current.droppedCount) changed = true

            if (changed) {
                writeState(
                    prefs,
                    current.copy(
                        events = updatedEvents,
                        droppedCount = remainingDropped,
                    ),
                )
            }
        }
        return changed
    }

    private fun appendEvent(
        existing: List<StoredUserSwitchEvent>,
        event: StoredUserSwitchEvent,
    ): AppendResult {
        val updated = existing.toMutableList()
        var dropped = 0L
        while (updated.size >= USER_SWITCH_QUEUE_CAP) {
            val dropIndex = updated.indexOfFirst { it.returned_at != null }
            if (dropIndex < 0) return AppendResult(updated, dropped)
            updated.removeAt(dropIndex)
            dropped++
        }
        updated += event
        return AppendResult(updated, dropped)
    }

    private fun durationMillis(event: StoredUserSwitchEvent, returned: UserSwitchTime): Long? =
        if (
            event.boot_marker != null &&
            event.boot_marker == returned.bootMarker &&
            event.background_elapsed_realtime_ms != null &&
            returned.elapsedRealtimeMillis >= event.background_elapsed_realtime_ms
        ) {
            returned.elapsedRealtimeMillis - event.background_elapsed_realtime_ms
        } else {
            null
        }

    private fun sameClosedVersion(
        current: StoredUserSwitchEvent,
        uploaded: StoredUserSwitchEvent,
    ): Boolean =
        current.returned_at != null &&
            current.client_event_id == uploaded.client_event_id &&
            current.background_at == uploaded.background_at &&
            current.returned_at == uploaded.returned_at &&
            current.duration_ms == uploaded.duration_ms &&
            current.source == uploaded.source

    private fun readState(prefs: Preferences): RecorderState {
        val state = prefs[STATE]
            ?.takeIf { it in VALID_STATES }
            ?: USER_SWITCH_STATE_UNKNOWN
        return RecorderState(
            androidUserState = state,
            events = decodeEvents(prefs[EVENTS]),
            droppedCount = (prefs[DROPPED_COUNT] ?: 0L).coerceAtLeast(0L),
        )
    }

    private fun writeState(prefs: androidx.datastore.preferences.core.MutablePreferences, state: RecorderState) {
        prefs[STATE] = state.androidUserState
        prefs[EVENTS] = json.encodeToString(eventListSerializer, state.events)
        prefs[DROPPED_COUNT] = state.droppedCount.coerceAtLeast(0L)
    }

    private fun decodeEvents(value: String?): List<StoredUserSwitchEvent> =
        value?.takeIf(String::isNotBlank)?.let {
            runCatching { json.decodeFromString(eventListSerializer, it) }.getOrDefault(emptyList())
        }.orEmpty()

    private fun UserSwitchClock.now(): UserSwitchTime = UserSwitchTime(
        wallTimeMillis = wallTimeMillis(),
        elapsedRealtimeMillis = elapsedRealtimeMillis(),
        bootMarker = bootMarker(),
    )

    private fun safeAdd(first: Long, second: Long): Long =
        if (second > 0L && first > Long.MAX_VALUE - second) Long.MAX_VALUE else first + second

    private companion object {
        val EVENTS = stringPreferencesKey("user_switch_events")
        val STATE = stringPreferencesKey("android_user_state")
        val DROPPED_COUNT = longPreferencesKey("user_switch_dropped_count")
        val VALID_STATES = setOf(
            USER_SWITCH_STATE_UNKNOWN,
            USER_SWITCH_STATE_FOREGROUND,
            USER_SWITCH_STATE_BACKGROUND,
        )
    }
}
