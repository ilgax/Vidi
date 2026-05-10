package com.vidi.android

import android.content.Intent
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
import androidx.lifecycle.lifecycleScope
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockActivity
import com.vidi.android.ui.navigation.NavGraph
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
                if (lockedUntil == "indefinite") {
                    startLockActivity(lockedUntil)
                } else {
                    try {
                        val until = ZonedDateTime.parse(lockedUntil)
                        if (until.isAfter(ZonedDateTime.now())) {
                            startLockActivity(lockedUntil)
                        } else {
                            deviceStore.clearLockState()
                        }
                    } catch (e: Exception) {
                        deviceStore.clearLockState()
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

    private fun startLockActivity(until: String) {
        val intent = Intent(this, LockActivity::class.java).apply {
            putExtra("until", until)
            addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
        }
        startActivity(intent)
        finish()
    }
}
