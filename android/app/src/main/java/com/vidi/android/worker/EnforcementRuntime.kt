package com.vidi.android.worker

import android.content.Context
import android.app.KeyguardManager
import android.app.admin.DevicePolicyManager
import android.content.ComponentName
import android.content.BroadcastReceiver
import android.content.Intent
import android.content.IntentFilter
import android.os.SystemClock
import android.provider.Settings
import androidx.core.content.ContextCompat
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.StoredLockState
import com.vidi.android.data.api.DesiredLockState
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock

/** One enforcement owner per app process; a tunnel restart never replaces its state. */
internal class EnforcementRuntime private constructor(private val context: Context) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val store = DeviceStore(context)
    private val lockUpdates = Mutex()
    val foreground = ForegroundAppTracker(context, scope, reconcileEnforcement = ::reconcileLock)
    private val appBlocking = AppBlockMonitor(context, store, scope, foreground,
        secureLockActive = { reportedLock.active })
    private val clients = EnforcementClients(
        start = appBlocking::startMonitoring,
        stop = appBlocking::stopMonitoring,
    )

    private val overlay by lazy { SecureLockOverlay(context, { accessibilityService }, ::reconcileLock) }
    private val keyguard = context.getSystemService(KeyguardManager::class.java)
    private val admin = context.getSystemService(DevicePolicyManager::class.java)
    private val enforcer by lazy {
        SecureLockEnforcer(object : SecureLockPlatform {
            override fun attach(state: StoredLockState) = overlay.attach(state)
            override fun remove() = overlay.remove()
            override fun adminActive() = admin.isAdminActive(ComponentName(context, VidiAdminReceiver::class.java))
            override fun keyguardLocked() = keyguard.isKeyguardLocked
            override fun interactive() = context.getSystemService(android.os.PowerManager::class.java).isInteractive
            override fun elapsedRealtime() = SystemClock.elapsedRealtime()
            override fun lockNow(): Boolean = runCatching { admin.lockNow() }.isSuccess
        })
    }
    @Volatile private var reportedLock = SecureLockHealth()

    init {
        foreground.start()
        appBlocking.start()
        scope.launch(Dispatchers.Main.immediate) {
            val marker = SecureLockMarkerStore(context).read()
            if (marker != null) enforcer.committed(recoverSecureLockState(StoredLockState(), marker))
            publishLockHealth()
            // Credential-protected presentation is optional for enforcing the marker.
            store.lockStateFlow.collect { state ->
                val existingMarker = SecureLockMarkerStore(context).read()
                if (existingMarker == null || state.revision > existingMarker.revision) {
                    runCatching { SecureLockMarkerStore(context).commit(state) }
                        .onFailure { android.util.Log.e("SecureLock", "Cannot persist boot recovery intent", it) }
                }
                enforcer.committed(state)
                publishLockHealth()
            }
        }
        ContextCompat.registerReceiver(context, object : BroadcastReceiver() {
            override fun onReceive(context: Context, intent: Intent) { reconcileLock() }
        }, IntentFilter().apply {
            addAction(Intent.ACTION_USER_PRESENT)
            addAction(Intent.ACTION_SCREEN_ON)
            addAction(Intent.ACTION_SCREEN_OFF)
            addAction(Intent.ACTION_USER_UNLOCKED)
        }, ContextCompat.RECEIVER_NOT_EXPORTED)
        context.contentResolver.registerContentObserver(
            Settings.Secure.getUriFor(Settings.Secure.ENABLED_ACCESSIBILITY_SERVICES), false,
            object : android.database.ContentObserver(android.os.Handler(android.os.Looper.getMainLooper())) {
                override fun onChange(selfChange: Boolean) {
                    if (AccessibilityAccess.state(context) == "disabled") {
                        accessibilityService?.let(::accessibilityDisconnected)
                    }
                    overlay.capabilityChanged()
                    reconcileLock()
                    HeartbeatWorker.triggerNow(context)
                }
            },
        )
    }

    suspend fun applyAuthoritativeLock(state: DesiredLockState): LockReconcileResult = lockUpdates.withLock {
        // Cancellation (including replacement of a heartbeat) cannot interrupt enforcement
        // after the authenticated revision has committed to the Direct Boot marker.
        withContext(NonCancellable) {
            try {
                LockStateReconciler(store).applyAuthoritative(state)
            } finally {
                val persisted = runCatching { store.lockStateFlow.first() }.getOrElse {
                    recoverSecureLockState(StoredLockState(), SecureLockMarkerStore(context).read())
                }
                withContext(Dispatchers.Main.immediate) {
                    enforcer.committed(persisted)
                    publishLockHealth()
                }
            }
        }
    }

    fun reconcileLock() {
        scope.launch(Dispatchers.Main.immediate) {
            enforcer.reconcile()
            publishLockHealth()
        }
    }

    fun lockHealth(): SecureLockHealth = reportedLock.copy(
        device_admin_active = admin.isAdminActive(ComponentName(context, VidiAdminReceiver::class.java)),
        secure_credential = keyguard.isDeviceSecure,
        accessibility_enabled = AccessibilityAccess.state(context) == "enabled",
        accessibility_connected = accessibilityService != null,
        application_overlay_available = Settings.canDrawOverlays(context),
        keyguard_locked = keyguard.isKeyguardLocked,
    )

    private fun publishLockHealth() {
        val next = lockHealth().copy(
            applied_revision = enforcer.state.revision.coerceAtLeast(0),
            active = enforcer.state.lockedUntil != null,
            accessibility_overlay_active = overlay.active() == SecureLockSurface.ACCESSIBILITY,
            application_overlay_active = overlay.active() == SecureLockSurface.APPLICATION,
            system_lock_succeeded = enforcer.systemLockSucceeded,
        )
        if (next != reportedLock) {
            reportedLock = next
            appBlocking.foregroundChanged()
            HeartbeatWorker.reportEnforcementHealth(context)
        }
    }

    fun setVpnMonitoring(active: Boolean) = clients.set("vpn", active)

    @Volatile var accessibilityService: VidiAccessibilityService? = null
        private set

    fun accessibilityConnected(service: VidiAccessibilityService) {
        accessibilityService = service
        foreground.setAccessibilityAvailable(true)
        clients.set("accessibility", true)
        overlay.capabilityChanged()
        reconcileLock()
    }

    fun accessibilityDisconnected(service: VidiAccessibilityService) {
        if (accessibilityService !== service) return
        accessibilityService = null
        foreground.setAccessibilityAvailable(false)
        clients.set("accessibility", false)
        appBlocking.foregroundChanged()
        overlay.capabilityChanged()
        reconcileLock()
    }

    fun onAccessibilityForeground(packageName: String) {
        reconcileLock()
        if (enforcer.state.lockedUntil != null) return
        // Our ordinary blocker creates its own window transition, not an app switch.
        if (packageName == context.packageName && appBlocking.isShowingBlocker()) return
        foreground.onAccessibilityForeground(packageName)
        appBlocking.foregroundChanged()
    }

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
