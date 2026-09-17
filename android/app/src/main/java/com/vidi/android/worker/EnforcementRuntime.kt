package com.vidi.android.worker

import android.content.Context
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob

/** One enforcement owner per app process; a tunnel restart never replaces its state. */
internal class EnforcementRuntime private constructor(context: Context) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    val foreground = ForegroundAppTracker(context, scope)
    private val appBlocking = AppBlockMonitor(context, DeviceStore(context), scope, foreground)
    private val clients = EnforcementClients(
        start = appBlocking::startMonitoring,
        stop = appBlocking::stopMonitoring,
    )

    init {
        foreground.start()
        appBlocking.start()
    }

    fun setVpnMonitoring(active: Boolean) = clients.set("vpn", active)

    companion object {
        @Volatile private var instance: EnforcementRuntime? = null

        fun get(context: Context): EnforcementRuntime = instance ?: synchronized(this) {
            instance ?: EnforcementRuntime(context.applicationContext).also { instance = it }
        }
    }
}

/** Idempotent lifecycle leases keep independent producers from stopping each other. */
internal class EnforcementClients(private val start: () -> Unit, private val stop: () -> Unit) {
    private val active = mutableSetOf<String>()

    @Synchronized fun set(client: String, enabled: Boolean) {
        val wasActive = active.isNotEmpty()
        if (enabled) active.add(client) else active.remove(client)
        if (!wasActive && active.isNotEmpty()) start()
        if (wasActive && active.isEmpty()) stop()
    }
}
