package com.vidi.android.worker

import android.service.notification.NotificationListenerService
import android.service.notification.StatusBarNotification
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel

class VidiNotificationListenerService : NotificationListenerService() {
    private val serviceScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private var stateCache: NotificationSuppressionStateCache? = null
    private var suppressionPolicy: NotificationSuppressionPolicy? = null

    override fun onCreate() {
        super.onCreate()
        val cache = NotificationSuppressionStateCache(
            protectedPackages = runCatching {
                AppBlockProtectedPackages.resolve(applicationContext)
            }.getOrDefault(setOf(applicationContext.packageName)),
            deviceStore = DeviceStore(applicationContext),
            scope = serviceScope,
        )
        stateCache = cache
        suppressionPolicy = NotificationSuppressionPolicy(
            ownPackageName = applicationContext.packageName,
            stateProvider = cache::currentState,
        )
        cache.start()
    }

    override fun onNotificationPosted(sbn: StatusBarNotification) {
        // Only packageName and key are used. Notification contents and extras
        // are deliberately never inspected, persisted, or transmitted.
        val shouldSuppress = suppressionPolicy?.shouldSuppressNotification(sbn.packageName) == true
        if (shouldSuppress) {
            runCatching { cancelNotification(sbn.key) }
        }
    }

    override fun onDestroy() {
        stateCache?.stop()
        stateCache = null
        suppressionPolicy = null
        serviceScope.cancel()
        super.onDestroy()
    }
}
