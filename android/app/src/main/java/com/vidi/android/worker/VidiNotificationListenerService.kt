package com.vidi.android.worker

import android.content.ComponentName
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
    private var mediaCollector: MediaSessionCollector? = null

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
        mediaCollector = runCatching {
            MediaSessionCollector(
                context = applicationContext,
                runtime = MediaActivityRuntime.get(applicationContext),
                scope = serviceScope,
                listenerComponent = ComponentName(
                    applicationContext,
                    VidiNotificationListenerService::class.java,
                ),
            )
        }.onFailure {
            android.util.Log.w("MediaActivity", "Media activity collector unavailable", it)
        }.getOrNull()
    }

    override fun onListenerConnected() {
        super.onListenerConnected()
        // Android only exposes getActiveSessions() to a connected, approved
        // notification listener. Attach here so existing notification
        // suppression behavior is untouched when access is not yet granted.
        mediaCollector?.start()
    }

    override fun onListenerDisconnected() {
        mediaCollector?.stop()
        super.onListenerDisconnected()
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
        mediaCollector?.stop()
        mediaCollector = null
        stateCache?.stop()
        stateCache = null
        suppressionPolicy = null
        serviceScope.cancel()
        super.onDestroy()
    }
}
