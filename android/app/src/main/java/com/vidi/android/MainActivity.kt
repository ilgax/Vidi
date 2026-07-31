package com.vidi.android

import android.content.Intent
import android.net.VpnService
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.runtime.SideEffect
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.toArgb
import androidx.core.view.WindowCompat
import androidx.core.content.ContextCompat
import androidx.lifecycle.lifecycleScope
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockActivity
import com.vidi.android.ui.navigation.NavGraph
import com.vidi.android.worker.LockNotification
import com.vidi.android.worker.HeartbeatWorker
import com.vidi.android.worker.VidiVpnService
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import java.time.ZonedDateTime

class MainActivity : ComponentActivity() {
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        
        // Handle status bar color and icons
        WindowCompat.setDecorFitsSystemWindows(window, false)

        val deviceStore = DeviceStore(this)
        lifecycleScope.launch {
            val lockedUntil = deviceStore.lockedUntilFlow.first()
            if (lockedUntil != null) {
                val lockMessage = deviceStore.lockMessageFlow.first()
                val lockImageUrl = deviceStore.lockImageUrlFlow.first()
                if (lockedUntil == "indefinite") {
                    startLockActivity(lockedUntil, lockMessage, lockImageUrl)
                } else {
                    try {
                        val until = ZonedDateTime.parse(lockedUntil)
                        if (until.isAfter(ZonedDateTime.now())) {
                            startLockActivity(lockedUntil, lockMessage, lockImageUrl)
                        } else {
                            deviceStore.clearLockState()
                            LockNotification.cancel(this@MainActivity)
                        }
                    } catch (e: Exception) {
                        deviceStore.clearLockState()
                        LockNotification.cancel(this@MainActivity)
                    }
                }
            }
        }
        
        setContent {
            MaterialTheme {
                val view = androidx.compose.ui.platform.LocalView.current
                if (!view.isInEditMode) {
                    SideEffect {
                        val window = (view.context as android.app.Activity).window
                        window.statusBarColor = Color.Transparent.toArgb()
                        WindowCompat.getInsetsController(window, view).isAppearanceLightStatusBars = true
                    }
                }
                Surface(
                    modifier = Modifier.fillMaxSize(),
                    color = MaterialTheme.colorScheme.background
                ) {
                    NavGraph()
                }
            }
        }
    }

    override fun onStart() {
        super.onStart()
        resumeMonitoringIfReady()
    }

    private fun resumeMonitoringIfReady() {
        lifecycleScope.launch {
            val deviceId = DeviceStore(this@MainActivity).deviceIdFlow.first()
            if (deviceId.isNullOrEmpty()) {
                return@launch
            }

            HeartbeatWorker.triggerNow(applicationContext)
            if (VpnService.prepare(this@MainActivity) == null) {
                ContextCompat.startForegroundService(
                    this@MainActivity,
                    Intent(this@MainActivity, VidiVpnService::class.java),
                )
            }
        }
    }

    private fun startLockActivity(until: String, message: String? = null, imageUrl: String? = null) {
        val intent = Intent(this, LockActivity::class.java).apply {
            putExtra("until", until)
            if (message != null) putExtra("message", message)
            if (imageUrl != null) putExtra("image_url", imageUrl)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        startActivity(intent)
        finish()
    }
}
