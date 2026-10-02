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
import com.vidi.android.data.local.EnrollmentIdentity
import com.vidi.android.data.api.LocalLockAuthorization
import com.vidi.android.ui.SecurityKeyOverrideActivity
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

/**
 * The shared 500 ms UsageStats loop only runs while some consumer actually
 * needs foreground discovery: the VPN/DNS evidence contract, or app blocking
 * whose Accessibility primary signal is unavailable. Event-driven Accessibility
 * blocking and ordinary process existence never start it.
 */
internal fun needsUsageStatsForegroundTracking(
    vpnMonitoring: Boolean,
    accessibilityConnected: Boolean,
    appBlockPolicyActive: Boolean,
): Boolean = vpnMonitoring || (appBlockPolicyActive && !accessibilityConnected)

/** Hosts of Credential Manager and security-key UI that may cover the override Activity. */
internal val LOCAL_OVERRIDE_CREDENTIAL_UI_PACKAGES = setOf(
    "com.google.android.gms",
    "com.android.credentialmanager",
)

/**
 * While a requested credential surface has stopped the override Activity, a
 * home screen or any launchable app in front means the student left the
 * ceremony, so it is revoked rather than waiting for the deadline.
 */
internal fun leavesLocalOverride(
    packageName: String,
    ownPackage: String,
    homePackages: Set<String>,
    launchable: (String) -> Boolean,
): Boolean = packageName != ownPackage && packageName !in LOCAL_OVERRIDE_CREDENTIAL_UI_PACKAGES &&
    (packageName in homePackages || launchable(packageName))

/** One enforcement owner per app process; a tunnel restart never replaces its state. */
internal class EnforcementRuntime private constructor(private val context: Context) {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
    private val store = DeviceStore(context)
    private val lockUpdates = Mutex()
    val foreground = ForegroundAppTracker(context, scope, reconcileEnforcement = ::reconcileLock)
    private val appBlocking: AppBlockMonitor = AppBlockMonitor(
        context,
        store,
        scope,
        foreground,
        secureLockActive = { reportedLock.active },
        onPolicyActiveChanged = { active ->
            clients.set("policy", active)
            refreshForegroundTracking()
        },
    )
    private val clients: EnforcementClients = EnforcementClients(
        start = appBlocking::startMonitoring,
        stop = appBlocking::stopMonitoring,
    )
    private val foregroundTracking = EnforcementClients(
        start = foreground::start,
        stop = foreground::stop,
    )
    @Volatile private var vpnMonitoring = false

    private val handler = android.os.Handler(android.os.Looper.getMainLooper())
    private val deadlineTask = Runnable { deadlineAt = null; enforcer.reconcile(); publishLockHealth(); validateOverrideActivity() }
    private var deadlineAt: Long? = null
    @Volatile private var overrideToken: String? = null
    private var overrideLease: LocalOverrideLease? = null
    @Volatile private var overrideActivity: SecurityKeyOverrideActivity? = null
    private var overrideSurface = SecureLockSurface.NONE

    private val overlay by lazy { SecureLockSurfaceHost.overlay(context) }
    private val keyguard = context.getSystemService(KeyguardManager::class.java)
    private val admin = context.getSystemService(DevicePolicyManager::class.java)
    private val enforcer: SecureLockEnforcer by lazy {
        SecureLockEnforcer(object : SecureLockPlatform {
            override fun attach(state: StoredLockState): SecureLockSurface =
                if (overrideActivity?.contained() == true && enforcer.ceremonyRevision == state.revision) overrideSurface
                else overlay.attach(state)
            override fun remove() {
                overlay.remove()
                overrideActivity?.finish()
                overrideActivity = null
                overrideLease?.revoke()
                overrideLease = null
                overrideToken = null
            }
            override fun adminActive() = admin.isAdminActive(ComponentName(context, VidiAdminReceiver::class.java))
            override fun keyguardLocked() = keyguard.isKeyguardLocked
            override fun interactive() = context.getSystemService(android.os.PowerManager::class.java).isInteractive
            override fun elapsedRealtime() = SystemClock.elapsedRealtime()
            override fun ceremonyContained(): Boolean = overrideActivity?.contained() ?: (overlay.active() == enforcer.surface)
            override fun scheduleReconcile(delayMillis: Long) {
                val at = SystemClock.elapsedRealtime() + delayMillis
                if (deadlineAt?.let { it <= at } == true) return
                handler.removeCallbacks(deadlineTask)
                deadlineAt = at
                handler.postDelayed(deadlineTask, delayMillis)
            }
            override fun lockNow(): Boolean = runCatching { admin.lockNow() }.isSuccess
        })
    }
    @Volatile private var reportedLock = SecureLockHealth()

    init {
        // Synchronous Direct Boot handoff: hydrate the active device-protected
        // marker into the enforcer BEFORE any runtime callback (surface attach,
        // Accessibility adoption) can reconcile the default unlocked state and
        // remove the pre-armed blocker.
        initializeSecureLockHandoff(
            marker = SecureLockMarkerStore(context).read(),
            enforcer = enforcer,
            adoptRuntimeCallbacks = {
                SecureLockSurfaceHost.setChangedListener(::reconcileLock)
                SecureLockSurfaceHost.setArtworkListeners(
                    down = { enforcer.artworkDown() },
                    tap = { if (enforcer.artworkTap()) launchLocalOverride() },
                )
                // Adopt an AccessibilityService that connected before
                // credential unlock through the Direct Boot pre-arm path.
                SecureLockSurfaceHost.accessibilityService?.let(::accessibilityConnected)
            },
        )
        // The policy-cache observer is cheap; the 500 ms tracker and the
        // app-block monitor start only when a runtime lease requires them.
        appBlocking.start()
        scope.launch(Dispatchers.Main.immediate) {
            // The before-unlock surface may already be attached; reconcile with
            // the hydrated state so the existing blocker is adopted in place.
            enforcer.reconcile()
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
                validateOverrideActivity()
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
                    validateOverrideActivity()
                }
            }
        }
    }

    /**
     * Terminal Secure Lock release for an authenticated server-side device
     * removal (HTTP 404 / DEVICE_REMOVED) only. This is the one lifecycle
     * operation allowed to bypass monotonic revision protection: the device
     * must not remain Secure Locked after authoritative unenrollment, and a
     * fresh enrollment must be able to start from a clean revision domain.
     */
    suspend fun clearForAuthoritativeUnenrollment() = lockUpdates.withLock {
        withContext(NonCancellable) {
            withContext(Dispatchers.Main.immediate) {
                enforcer.resetForAuthoritativeUnenrollment()
                publishLockHealth()
            }
            store.clearLockForAuthoritativeUnenrollment()
        }
    }

    fun reconcileLock() {
        scope.launch(Dispatchers.Main.immediate) {
            enforcer.reconcile()
            publishLockHealth()
            validateOverrideActivity()
        }
    }

    private fun launchLocalOverride() {
        val token = java.util.UUID.randomUUID().toString()
        overrideToken = token
        overrideLease = LocalOverrideLease(
            enforcer.ceremonyExpiresAt() ?: SystemClock.elapsedRealtime(), SystemClock::elapsedRealtime,
            contained = { overrideToken == token && overrideActivity?.contained() == true },
        )
        overrideSurface = enforcer.surface
        runCatching {
            context.startActivity(Intent(context, SecurityKeyOverrideActivity::class.java)
                .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK).putExtra("ceremony", token))
        }.onFailure { cancelLocalOverride(token) }
    }

    /** Called only after the opaque Activity has drawn its first frame. */
    fun claimLocalOverride(token: String, activity: SecurityKeyOverrideActivity): Long? {
        val revision = enforcer.ceremonyRevision ?: return null
        if (overrideToken != token || !activity.contained() || !enforcer.ceremonyValid(revision)) return null
        overrideActivity = activity
        overlay.remove()
        enforcer.reconcile()
        return revision.takeIf { enforcer.ceremonyRevision == it }
    }

    fun localOverrideValid(token: String, revision: Long): Boolean =
        overrideToken == token && overrideActivity?.contained() == true && enforcer.ceremonyValid(revision)

    fun cancelLocalOverride(token: String) {
        if (overrideToken != token) return
        val activity = overrideActivity
        overrideActivity = null
        overrideLease?.revoke()
        overrideLease = null
        overrideToken = null
        enforcer.cancelCeremony()
        publishLockHealth()
        activity?.finish()
    }

    private fun homePackages(): Set<String> = runCatching {
        context.packageManager.queryIntentActivities(
            Intent(Intent.ACTION_MAIN).addCategory(Intent.CATEGORY_HOME), 0,
        ).mapNotNull { it.activityInfo?.packageName }.toSet()
    }.getOrDefault(emptySet())

    private fun validateOverrideActivity() {
        if (enforcer.ceremonyRevision == null) {
            val activity = overrideActivity
            overrideActivity = null
            overrideLease?.revoke()
            overrideLease = null
            overrideToken = null
            activity?.finish()
        }
    }

    suspend fun syncLocalAuthorization(identity: EnrollmentIdentity,
        authorization: LocalLockAuthorization) = lockUpdates.withLock {
        val previous = store.localLockAuthorization()
        if (store.syncLocalLockAuthorization(identity, authorization) && previous != authorization) withContext(Dispatchers.Main.immediate) {
            overrideToken?.let(::cancelLocalOverride)
        }
    }

    internal suspend fun completeLocalOverride(token: String, revision: Long,
        identity: EnrollmentIdentity,
        authorization: LocalLockAuthorization,
        attempt: LocalWebAuthnAttempt, assertion: String): Boolean = lockUpdates.withLock {
        withContext(Dispatchers.Main.immediate) {
            if (!localOverrideValid(token, revision) || !attempt.verify(assertion)) return@withContext false
            // Prevent cancellation between durable audit and boot persistence.
            withContext(NonCancellable) commit@{
                val lease = overrideLease ?: return@commit false
                if (!store.overrideLocalLock(identity, revision, authorization, lease)) return@commit false
                enforcer.committed(store.lockStateFlow.first())
                publishLockHealth()
                LockNotification.cancel(context)
                context.sendBroadcast(Intent("com.vidi.android.UNLOCK").setPackage(context.packageName))
                runCatching { HeartbeatWorker.triggerNow(context) }
                true
            }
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
            active = enforcer.state.effectiveLocked,
            local_override_revision = enforcer.state.overrideRevision,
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

    fun setVpnMonitoring(active: Boolean) {
        vpnMonitoring = active
        clients.set("vpn", active)
        refreshForegroundTracking()
    }

    private fun refreshForegroundTracking() {
        foregroundTracking.set(
            "usage_stats",
            needsUsageStatsForegroundTracking(
                vpnMonitoring = vpnMonitoring,
                accessibilityConnected = accessibilityService != null,
                appBlockPolicyActive = appBlocking.hasActivePolicy(),
            ),
        )
    }

    val accessibilityService: VidiAccessibilityService?
        get() = SecureLockSurfaceHost.accessibilityService

    fun accessibilityConnected(service: VidiAccessibilityService) {
        SecureLockSurfaceHost.setAccessibility(service)
        foreground.setAccessibilityAvailable(true)
        clients.set("accessibility", true)
        refreshForegroundTracking()
        overlay.capabilityChanged()
        reconcileLock()
    }

    fun accessibilityDisconnected(service: VidiAccessibilityService) {
        if (accessibilityService !== service) return
        SecureLockSurfaceHost.setAccessibility(null)
        foreground.setAccessibilityAvailable(false)
        clients.set("accessibility", false)
        refreshForegroundTracking()
        appBlocking.foregroundChanged()
        overlay.capabilityChanged()
        reconcileLock()
    }

    fun onAccessibilityForeground(packageName: String) {
        if (overrideActivity?.delegatedAway() == true && leavesLocalOverride(packageName, context.packageName,
                homePackages(), { context.packageManager.getLaunchIntentForPackage(it) != null })) {
            overrideToken?.let(::cancelLocalOverride)
        }
        reconcileLock()
        if (enforcer.state.effectiveLocked) return
        // Our ordinary blocker creates its own window transition, not an app switch.
        if (packageName == context.packageName && appBlocking.isShowingBlocker()) return
        foreground.onAccessibilityForeground(packageName)
        appBlocking.foregroundChanged()
    }

    companion object {
        @Volatile private var instance: EnforcementRuntime? = null

        /** The already-created runtime, if any. Never constructs one. */
        fun existing(): EnforcementRuntime? = instance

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
