package com.vidi.android.worker

import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.EnrollmentIdentity
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.map

/**
 * The exact enrollment a telemetry batch belongs to. The generation changes on
 * every enrollment even when the signed device token payload is reused by a
 * reactivated device row.
 */
internal interface MediaActivityEnrollmentSource {
    suspend fun current(): EnrollmentIdentity?

    /** Enrollment presence for the collector; independent of generation. */
    val active: Flow<Boolean>
}

internal class DeviceStoreEnrollmentSource(
    private val deviceStore: DeviceStore,
) : MediaActivityEnrollmentSource {
    override suspend fun current(): EnrollmentIdentity? = deviceStore.ensureEnrollmentIdentity()

    override val active: Flow<Boolean> =
        deviceStore.deviceIdFlow.map { !it.isNullOrEmpty() }
}