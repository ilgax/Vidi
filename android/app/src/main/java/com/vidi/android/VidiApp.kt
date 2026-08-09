package com.vidi.android

import android.app.Application
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.security.PlayIntegrityClient
import com.vidi.android.worker.IntegrityCoordinatorWorker
import com.vidi.android.worker.ProtectionHealthCollector
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

class VidiApp : Application() {
    private val appScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)

    override fun onCreate() {
        super.onCreate()

        val deviceStore = DeviceStore(this)
        ApiClient.init(deviceStore)

        appScope.launch {
            ProtectionHealthCollector.devModeOverride = deviceStore.devModeFlow.first()
        }

        // Play Integrity warm-up is asynchronous and never blocks startup.
        // The provider is prepared only when configured with a cloud project
        // number; local debug and CI builds skip the whole Play path.
        PlayIntegrityClient(this).warmUp()

        // Schedule the periodic integrity job and run one immediately after
        // app start when an enrolled device identity exists. This is entirely
        // independent of the heartbeat worker.
        IntegrityCoordinatorWorker.schedule(this)
        appScope.launch {
            val deviceId = deviceStore.deviceIdFlow.first()
            if (!deviceId.isNullOrBlank()) {
                IntegrityCoordinatorWorker.checkNow(this@VidiApp)
            }
        }
    }
}
