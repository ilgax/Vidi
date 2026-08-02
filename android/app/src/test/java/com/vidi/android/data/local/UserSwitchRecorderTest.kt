package com.vidi.android.data.local

import androidx.datastore.core.DataStore
import androidx.datastore.preferences.core.Preferences
import androidx.datastore.preferences.core.emptyPreferences
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.api.CheckinResponseData
import com.vidi.android.data.api.UserSwitchAck
import com.vidi.android.data.api.UserSwitchEvent
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class UserSwitchRecorderTest {
    @Test
    fun reversedAndDuplicateBroadcastsDoNotCreateOrCorruptIntervals() = runBlocking {
        val clock = FakeClock()
        val backingStore = UserSwitchInMemoryPreferencesDataStore()
        val recorder = UserSwitchRecorder(backingStore, clock)

        assertTrue(recorder.recordForeground())
        assertTrue(recorder.snapshotForUpload(64).events.isEmpty())
        assertTrue(recorder.recordBackground())
        assertFalse(recorder.recordBackground())

        clock.advance(elapsed = 600L, wall = 600L)
        assertTrue(recorder.recordForeground())
        assertFalse(recorder.recordForeground())

        val event = recorder.snapshotForUpload(64).events.single()
        assertEquals(600L, event.duration_ms)
        assertEquals(USER_SWITCH_SOURCE_BROADCAST, event.source)
    }

    @Test
    fun persistedIntervalSurvivesRecorderRecreation() = runBlocking {
        val clock = FakeClock()
        val backingStore = UserSwitchInMemoryPreferencesDataStore()
        UserSwitchRecorder(backingStore, clock).recordBackground()

        val recreated = UserSwitchRecorder(backingStore, clock)
        val event = recreated.snapshotForUpload().events.single()

        assertNull(event.returned_at)
        assertEquals(USER_SWITCH_STATE_BACKGROUND, recreated.snapshotForUpload().androidUserState)
    }

    @Test
    fun durationUsesMonotonicTimeOnlyForTheSameBoot() = runBlocking {
        val sameBootClock = FakeClock()
        val sameBootRecorder = UserSwitchRecorder(UserSwitchInMemoryPreferencesDataStore(), sameBootClock)
        sameBootRecorder.recordBackground()
        sameBootClock.advance(elapsed = 1_200L, wall = 1_200L)
        sameBootRecorder.recordForeground()
        assertEquals(1_200L, sameBootRecorder.snapshotForUpload(64).events.single().duration_ms)

        val rebootClock = FakeClock()
        val rebootRecorder = UserSwitchRecorder(UserSwitchInMemoryPreferencesDataStore(), rebootClock)
        rebootRecorder.recordBackground()
        rebootClock.boot = "boot-b"
        rebootClock.elapsed = 100L
        rebootClock.wall = 9_100L
        rebootRecorder.recordForeground()
        assertNull(rebootRecorder.snapshotForUpload(64).events.single().duration_ms)
    }

    @Test
    fun v213BootCountMarkerIsStableWithoutUsingWallClock() {
        val first = stableBootMarker("42", "fallback-a")
        val second = stableBootMarker("42", "fallback-b")

        assertEquals(first, second)
        assertNotEquals(first, stableBootMarker("43", "fallback-a"))
    }

    @Test
    fun api31ReconciliationSynthesizesOnlyStateCheckTransitions() = runBlocking {
        val clock = FakeClock()
        val recorder = UserSwitchRecorder(UserSwitchInMemoryPreferencesDataStore(), clock)

        assertTrue(recorder.reconcile(authoritativeForeground = true))
        assertTrue(recorder.snapshotForUpload().events.isEmpty())
        assertTrue(recorder.reconcile(authoritativeForeground = false))
        assertFalse(recorder.reconcile(authoritativeForeground = false))

        val open = recorder.snapshotForUpload().events.single()
        assertEquals(USER_SWITCH_SOURCE_STATE_CHECK, open.source)
        assertTrue(recorder.reconcile(authoritativeForeground = true))
        assertEquals(
            USER_SWITCH_SOURCE_STATE_CHECK,
            recorder.snapshotForUpload().events.single().source,
        )
    }

    @Test
    fun queueCapsAt64AndRetainsTheOpenInterval() = runBlocking {
        val clock = FakeClock()
        val recorder = UserSwitchRecorder(UserSwitchInMemoryPreferencesDataStore(), clock)
        repeat(USER_SWITCH_QUEUE_CAP) {
            recorder.recordBackground()
            clock.advance(elapsed = 1L, wall = 1L)
            recorder.recordForeground()
            clock.advance(elapsed = 1L, wall = 1L)
        }

        assertEquals(USER_SWITCH_QUEUE_CAP, recorder.snapshotForUpload(64).events.size)
        recorder.recordBackground()
        val withOpen = recorder.snapshotForUpload(64)

        assertEquals(USER_SWITCH_QUEUE_CAP, withOpen.events.size)
        assertEquals(1L, withOpen.droppedCount)
        assertTrue(withOpen.events.last().returned_at == null)
        assertFalse(recorder.recordBackground())
    }

    @Test
    fun acknowledgementsRetainOpenThenRemoveOnlyClosedVersion() = runBlocking {
        val clock = FakeClock()
        val recorder = UserSwitchRecorder(UserSwitchInMemoryPreferencesDataStore(), clock)
        recorder.recordBackground()
        val openUpload = recorder.snapshotForUpload()
        val openId = openUpload.events.single().client_event_id

        recorder.acknowledge(openUpload, UserSwitchAck(listOf(openId), 0L))
        clock.advance(elapsed = 5L, wall = 5L)
        recorder.recordForeground()
        val closeUpload = recorder.snapshotForUpload()
        assertEquals(openId, closeUpload.events.single().client_event_id)
        assertEquals(5L, closeUpload.events.single().duration_ms)

        recorder.acknowledge(openUpload, UserSwitchAck(listOf(openId), 0L))
        assertEquals(1, recorder.snapshotForUpload(64).events.size)
        recorder.acknowledge(closeUpload, UserSwitchAck(listOf(openId), 0L))
        assertTrue(recorder.snapshotForUpload(64).events.isEmpty())
    }

    @Test
    fun concurrentCloseCannotBeDeletedByAnAcknowledgedOpenUpload() = runBlocking {
        val clock = FakeClock()
        val recorder = UserSwitchRecorder(UserSwitchInMemoryPreferencesDataStore(), clock)
        recorder.recordBackground()
        val upload = recorder.snapshotForUpload()
        recorder.recordForeground()

        recorder.acknowledge(upload, UserSwitchAck(listOf(upload.events.single().client_event_id), 0L))

        val current = recorder.snapshotForUpload(64).events.single()
        assertTrue(current.returned_at != null)
        assertFalse(current.acknowledged)
    }

    @Test
    fun negativeAckAndOldResponseLeaveEventsAndDroppedCountUntouched() = runBlocking {
        val clock = FakeClock()
        val recorder = UserSwitchRecorder(UserSwitchInMemoryPreferencesDataStore(), clock)
        recorder.recordBackground()
        val upload = recorder.snapshotForUpload()

        assertFalse(
            recorder.acknowledge(
                upload,
                UserSwitchAck(listOf(upload.events.single().client_event_id), -1L),
            ),
        )
        assertEquals(1, recorder.snapshotForUpload(64).events.size)
        assertNull(CheckinResponseData(status = "ok").user_switch_ack)
    }

    @Test
    fun wireEventUsesOnlyTheFrozenFiveKeys() {
        val event = UserSwitchRecorderTestEvent.event
        val json = Json { encodeDefaults = true }
            .encodeToJsonElement(UserSwitchEvent.serializer(), event)
            .jsonObject

        assertEquals(
            setOf("client_event_id", "background_at", "returned_at", "duration_ms", "source"),
            json.keys,
        )
    }

    @Test
    fun checkinCarriesTheFrozenUserSwitchSummaryFields() {
        val event = UserSwitchRecorderTestEvent.event
        val json = Json { encodeDefaults = true }
            .encodeToJsonElement(
                CheckinRequestBody.serializer(),
                CheckinRequestBody(
                    android_user_state = USER_SWITCH_STATE_BACKGROUND,
                    user_switch_events = listOf(event),
                    user_switch_dropped_count = 3L,
                ),
            )
            .jsonObject

        assertEquals(USER_SWITCH_STATE_BACKGROUND, json["android_user_state"]?.toString()?.trim('"'))
        assertTrue(json["user_switch_events"] != null)
        assertEquals("3", json["user_switch_dropped_count"]?.toString())
    }

    private class FakeClock(
        var wall: Long = 0L,
        var elapsed: Long = 0L,
        var boot: String = "boot-a",
    ) : UserSwitchClock {
        override fun wallTimeMillis(): Long = wall

        override fun elapsedRealtimeMillis(): Long = elapsed

        override fun bootMarker(): String = boot

        fun advance(elapsed: Long, wall: Long) {
            this.elapsed += elapsed
            this.wall += wall
        }
    }
}

private object UserSwitchRecorderTestEvent {
    val event = com.vidi.android.data.api.UserSwitchEvent(
        client_event_id = "123e4567-e89b-12d3-a456-426614174000",
        background_at = "2026-08-02T12:00:00Z",
        returned_at = null,
        duration_ms = null,
        source = USER_SWITCH_SOURCE_BROADCAST,
    )
}

private class UserSwitchInMemoryPreferencesDataStore : DataStore<Preferences> {
    private val mutex = Mutex()
    private val state = MutableStateFlow<Preferences>(emptyPreferences())

    override val data: Flow<Preferences> = state

    override suspend fun updateData(transform: suspend (Preferences) -> Preferences): Preferences =
        mutex.withLock {
            val updated = transform(state.value)
            state.value = updated
            updated
        }
}
