package com.vidi.android

import android.content.Intent
import android.net.VpnService
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.result.contract.ActivityResultContracts
import androidx.activity.compose.setContent
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.systemBarsPadding
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.core.view.WindowCompat
import androidx.lifecycle.lifecycleScope
import com.vidi.android.data.local.StoredLockState
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockActivity
import com.vidi.android.ui.navigation.NavGraph
import com.vidi.android.ui.theme.VidiTheme
import com.vidi.android.ui.screens.FlexibleUpdatePromptDialog
import com.vidi.android.ui.screens.AppUpdateRequiredScreen
import com.vidi.android.ui.screens.FlexibleUpdateReadyBanner
import com.vidi.android.update.AppUpdateCoordinator
import com.vidi.android.update.hasEnrolledDeviceIdentity
import com.vidi.android.worker.LockNotification
import com.vidi.android.worker.HeartbeatWorker
import com.vidi.android.worker.VidiVpnService
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.launch
import java.time.ZonedDateTime

class MainActivity : ComponentActivity() {
    companion object {
        const val EXTRA_REPAIR_VPN = "com.vidi.android.extra.REPAIR_VPN"
        const val EXTRA_REQUIRED_UPDATE = "com.vidi.android.extra.REQUIRED_UPDATE"
        const val EXTRA_UPDATE_FROM_UNLOCK = "com.vidi.android.extra.UPDATE_FROM_UNLOCK"
        private const val VPN_REPAIR_REQUEST_CODE = 4101
    }

    private val renderedLockState = MutableStateFlow(StoredLockState())
    private val lockStateLoaded = MutableStateFlow(false)
    // Opened by the unlock prompt: the required-update screen offers Later.
    private val updateFromUnlock = MutableStateFlow(false)
    private lateinit var appUpdateCoordinator: AppUpdateCoordinator
    private val updateResultLauncher = registerForActivityResult(
        ActivityResultContracts.StartIntentSenderForResult(),
    ) { result ->
        if (::appUpdateCoordinator.isInitialized) {
            appUpdateCoordinator.onUpdateResult(result.resultCode)
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        
        WindowCompat.setDecorFitsSystemWindows(window, false)
        updateFromUnlock.value = intent.getBooleanExtra(EXTRA_UPDATE_FROM_UNLOCK, false)

        val deviceStore = DeviceStore(this)
        appUpdateCoordinator = AppUpdateCoordinator(this, updateResultLauncher)
        lifecycleScope.launch {
            deviceStore.lockStateFlow.collect { lockState ->
                renderedLockState.value = lockState
                lockStateLoaded.value = true
            }
        }
        lifecycleScope.launch {
            val lockState = deviceStore.lockStateFlow.first()
            renderedLockState.value = lockState
            val startupNow = ZonedDateTime.now()
            when (startupLockAction(lockState, startupNow)) {
                StartupLockAction.SHOW -> com.vidi.android.worker.EnforcementRuntime.get(this@MainActivity).reconcileLock()
                StartupLockAction.CLEAR -> {
                    if (deviceStore.clearLockStateAtRevision(lockState.revision)) {
                        LockNotification.cancel(this@MainActivity)
                    }
                }
                StartupLockAction.NONE -> Unit
            }
        }

        setContent {
            val lockState by renderedLockState.collectAsState()
            val lockLoaded by lockStateLoaded.collectAsState()
            val updateState by appUpdateCoordinator.state.collectAsState()
            val fromUnlock by updateFromUnlock.collectAsState()
            val lockActive = startupLockAction(lockState, ZonedDateTime.now()) == StartupLockAction.SHOW
            VidiTheme {
                val view = androidx.compose.ui.platform.LocalView.current
                val lightBars = !isSystemInDarkTheme()
                if (!view.isInEditMode) {
                    SideEffect {
                        val window = (view.context as android.app.Activity).window
                        window.statusBarColor = Color.Transparent.toArgb()
                        WindowCompat.getInsetsController(window, view).apply {
                            isAppearanceLightStatusBars = lightBars
                            isAppearanceLightNavigationBars = lightBars
                        }
                    }
                }
                Surface(
                    modifier = Modifier
                        .fillMaxSize()
                        .systemBarsPadding(),
                    color = MaterialTheme.colorScheme.background
                ) {
                    when {
                        !lockLoaded || lockActive -> Unit
                        updateState.isRequired -> AppUpdateRequiredScreen(
                            onRetry = appUpdateCoordinator::retryRequiredUpdate,
                            onOpenPlayStore = {
                                appUpdateCoordinator.openPlayStore(this@MainActivity)
                            },
                            onLater = if (fromUnlock) {
                                {
                                    updateFromUnlock.value = false
                                    moveTaskToBack(true)
                                }
                            } else {
                                null
                            },
                        )
                        else -> Box(modifier = Modifier.fillMaxSize()) {
                            NavGraph()
                            if (updateState.flexibleUpdateReady) {
                                FlexibleUpdateReadyBanner(
                                    onComplete = appUpdateCoordinator::completeFlexibleUpdate,
                                )
                            }
                            if (updateState.flexiblePromptAvailable) {
                                FlexibleUpdatePromptDialog(
                                    onLater = appUpdateCoordinator::dismissFlexibleUpdate,
                                    onUpdate = appUpdateCoordinator::acceptFlexibleUpdate,
                                )
                            }
                        }
                    }
                }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        resumeMonitoringIfReady()
        reconcileUpdatePolicyLifecycle(onStart = true)
    }

    override fun onResume() {
        super.onResume()
        reconcileUpdatePolicyLifecycle(onStart = false)
    }

    private fun reconcileUpdatePolicyLifecycle(onStart: Boolean) {
        lifecycleScope.launch {
            val deviceStore = DeviceStore(this@MainActivity)
            val lockState = deviceStore.lockStateFlow.first()
            if (!hasEnrolledDeviceIdentity(deviceStore.deviceIdFlow.first())) {
                appUpdateCoordinator.clearForUnenrollment()
                return@launch
            }
            if (startupLockAction(lockState, ZonedDateTime.now()) == StartupLockAction.SHOW) {
                return@launch
            }
            if (onStart) {
                appUpdateCoordinator.onStart()
            } else {
                appUpdateCoordinator.onResume()
            }
        }
    }

    private fun resumeMonitoringIfReady() {
        lifecycleScope.launch {
            val deviceId = DeviceStore(this@MainActivity).deviceIdFlow.first()
            if (deviceId.isNullOrEmpty()) {
                return@launch
            }

            HeartbeatWorker.triggerNow(applicationContext)
            VidiVpnService.reconcile(this@MainActivity, "app_foreground")
        }

        handleVpnRepairIntent(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        updateFromUnlock.value = intent.getBooleanExtra(EXTRA_UPDATE_FROM_UNLOCK, false)
        if (intent.getBooleanExtra(EXTRA_REQUIRED_UPDATE, false) &&
            ::appUpdateCoordinator.isInitialized
        ) {
            // The notification only brings the Activity forward. The existing
            // coordinator remains the sole owner of policy/Play decisions.
            reconcileUpdatePolicyLifecycle(onStart = false)
        }
        handleVpnRepairIntent(intent)
    }

    override fun onDestroy() {
        appUpdateCoordinator.close()
        super.onDestroy()
    }

    @Deprecated("Use the Activity Result API for new flows")
    override fun onActivityResult(requestCode: Int, resultCode: Int, data: Intent?) {
        super.onActivityResult(requestCode, resultCode, data)
        if (requestCode == VPN_REPAIR_REQUEST_CODE && resultCode == RESULT_OK) {
            resumeMonitoringIfReady()
        }
    }

    private fun handleVpnRepairIntent(intent: Intent?) {
        if (intent?.getBooleanExtra(EXTRA_REPAIR_VPN, false) != true) {
            return
        }
        intent.removeExtra(EXTRA_REPAIR_VPN)
        val vpnIntent = VpnService.prepare(this)
        if (vpnIntent != null) {
            startActivityForResult(vpnIntent, VPN_REPAIR_REQUEST_CODE)
        } else {
            resumeMonitoringIfReady()
        }
    }

    private fun startLockActivity() {
        val intent = Intent(this, LockActivity::class.java).apply {
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        startActivity(intent)
        finish()
    }
}
