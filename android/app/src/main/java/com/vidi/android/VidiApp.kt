package com.vidi.android

import android.app.Application
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.local.DeviceStore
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
    }
}
