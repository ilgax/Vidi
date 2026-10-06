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

class VidiApp : Application(), androidx.work.Configuration.Provider {
    // Also supports lazy WorkManager initialization after a Direct Boot start.
    override val workManagerConfiguration: androidx.work.Configuration
        get() = androidx.work.Configuration.Builder().build()
    private val appScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private var initialized = false

    override fun onCreate() {
        super.onCreate()
        if (!getSystemService(android.os.UserManager::class.java).isUserUnlocked) {
            // ACTION_USER_UNLOCKED is delivered to registered receivers. Keep this
            // callback credential-free until Android announces user availability.
            val receiver = object : android.content.BroadcastReceiver() {
                override fun onReceive(context: android.content.Context, intent: android.content.Intent) {
                    initializeAfterUnlock()
                    unregisterReceiver(this)
                }
            }
            androidx.core.content.ContextCompat.registerReceiver(this, receiver,
                android.content.IntentFilter(android.content.Intent.ACTION_USER_UNLOCKED),
                androidx.core.content.ContextCompat.RECEIVER_NOT_EXPORTED)
        }
        initializeAfterUnlock()
    }

    @Synchronized fun initializeAfterUnlock() {
        if (initialized || !getSystemService(android.os.UserManager::class.java).isUserUnlocked) return
        initialized = true

        val deviceStore = DeviceStore(this)
        ApiClient.init(deviceStore)
        com.vidi.android.worker.EnforcementRuntime.get(this)
        com.vidi.android.update.UnlockUpdatePrompt.register(this)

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
