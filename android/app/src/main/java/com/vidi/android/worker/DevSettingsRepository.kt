package com.vidi.android.worker

import android.content.Context
import com.vidi.android.data.api.*
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import retrofit2.Response

/** [detail] is diagnostic text shown to developers, never a secret. */
class DevControlException(val code: String, val detail: String? = null) : Exception(code)

fun <T> Response<DataResponse<T>>.devData(): T {
    if (!isSuccessful) {
        val code = runCatching {
            org.json.JSONObject(errorBody()?.string().orEmpty()).optString("error", "developer_request_failed")
        }.getOrDefault("developer_request_failed")
        throw DevControlException(code)
    }
    return body()?.data ?: throw DevControlException("invalid_server_response")
}

/** One writer for physical and remote controls; the server wins on conflicts. */
class DevSettingsRepository(context: Context) {
    private val app = context.applicationContext
    private val store = DeviceStore(app)
    companion object { private val mutex = Mutex() }

    suspend fun reconcile(): DevState = mutex.withLock {
        val token = store.deviceIdFlow.first() ?: throw DevControlException("device_unavailable")
        ApiClient.updateDeviceId(token)
        applyAndReport(token, ApiClient.api.getDevState(token).devData())
    }

    suspend fun mutate(session: String, revision: Long, settings: DevSettings): DevState = mutex.withLock {
        val token = store.deviceIdFlow.first() ?: throw DevControlException("device_unavailable")
        val desired = ApiClient.api.mutateDevState(token, session, DevStateMutation(revision, settings)).devData()
        applyAndReport(token, desired)
    }

    private suspend fun applyAndReport(token: String, state: DevState): DevState {
        require(token.split('.').getOrNull(1) == state.device_id)
        return DevSettingsReconciler(
            revision = { store.devSettingsRevisionFlow.first() },
            persist = { revision, settings -> store.applyDevSettings(revision, settings, token) },
            apply = {
                ProtectionHealthCollector.devModeOverride = it.dev_mode
                VidiVpnService.applyDeveloperSettings(app, it)
            },
            actual = store::readDevSettings,
            report = {
                check(store.deviceIdFlow.first() == token)
                ApiClient.api.reportDevState(token, it).devData()
            },
        ).reconcile(state)
    }
}

class DevSettingsReconciler(
    private val revision: suspend () -> Long,
    private val persist: suspend (Long, DevSettings) -> Unit,
    private val apply: suspend (DevSettings) -> Unit,
    private val actual: suspend () -> DevSettings,
    private val report: suspend (DevStateReport) -> DevState,
) {
    suspend fun reconcile(state: DevState): DevState {
        val last = revision()
        if (!DevRevisionPolicy.canApply(last, state.revision)) throw DevControlException("stale_revision")
        try {
            // Persist all settings atomically before touching enforcement. An equal
            // revision is deliberately reapplied after a crash or process restart.
            persist(state.revision, state.desired)
            apply(state.desired)
            val observed = actual()
            check(observed == state.desired.copy(hidden_packages = state.desired.hidden_packages.distinct().sorted()))
            return report(DevStateReport(state.revision, observed))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            runCatching {
                report(DevStateReport(state.revision, actual(), "device_apply_failed"))
            }
            throw failure
        }
    }
}

object DevRevisionPolicy {
    fun canApply(applied: Long, incoming: Long) = incoming > 0 && incoming >= applied
}
