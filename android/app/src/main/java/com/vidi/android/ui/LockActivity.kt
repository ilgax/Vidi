package com.vidi.android.ui

import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.os.Build
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.*
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Lock
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.lifecycleScope
import coil.compose.AsyncImage
import com.vidi.android.R
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.StoredLockState
import com.vidi.android.worker.LockNotification
import java.time.ZonedDateTime
import java.time.format.DateTimeFormatter
import java.time.format.FormatStyle
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.MutableStateFlow

class LockActivity : ComponentActivity() {
    private var pinningRequested = false
    private var expiryJob: Job? = null
    private val renderedLockState = MutableStateFlow(StoredLockState())

    private val unlockReceiver = object : BroadcastReceiver() {
        override fun onReceive(context: Context?, intent: Intent?) {
            releaseLockScreen()
        }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        // Make immersive
        WindowCompat.setDecorFitsSystemWindows(window, false)
        val controller = WindowInsetsControllerCompat(window, window.decorView)
        controller.hide(WindowInsetsCompat.Type.systemBars())
        controller.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE

        // Keep the best-effort unmanaged lock visible over the keyguard.
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)
        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O_MR1) {
            setShowWhenLocked(true)
            setTurnScreenOn(true)
        } else {
            @Suppress("DEPRECATION")
            window.addFlags(
                WindowManager.LayoutParams.FLAG_SHOW_WHEN_LOCKED or
                    WindowManager.LayoutParams.FLAG_TURN_SCREEN_ON
            )
        }

        // Prevent back button
        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {}
        })

        val deviceStore = DeviceStore(this)

        lifecycleScope.launch {
            deviceStore.lockStateFlow.collect { lockState ->
                renderedLockState.value = lockState
                expiryJob?.cancel()
                expiryJob = null

                if (lockState.lockedUntil == null) {
                    LockNotification.cancel(this@LockActivity)
                    releaseLockScreen()
                    return@collect
                }

                LockExpiryPolicy.remainingMillis(lockState.lockedUntil)?.let { remainingMillis ->
                    val revision = lockState.revision
                    expiryJob = launch {
                        delay(remainingMillis)
                        deviceStore.clearLockStateAtRevision(revision)
                    }
                }
            }
        }

        setContent {
            val lockState by renderedLockState.collectAsState()
            MaterialTheme {
                Surface(
                    modifier = Modifier.fillMaxSize(),
                    color = MaterialTheme.colorScheme.errorContainer
                ) {
                    Column(
                        modifier = Modifier
                            .fillMaxSize()
                            .padding(32.dp),
                        verticalArrangement = Arrangement.Center,
                        horizontalAlignment = Alignment.CenterHorizontally
                    ) {
                        if (!lockState.imageUrl.isNullOrBlank()) {
                            AsyncImage(
                                model = lockState.imageUrl,
                                contentDescription = stringResource(R.string.content_desc_lock_image),
                                placeholder = painterResource(id = R.drawable.focus_image),
                                error = painterResource(id = R.drawable.focus_image),
                                modifier = Modifier
                                    .size(250.dp)
                                    .padding(bottom = 16.dp),
                                contentScale = ContentScale.Fit
                            )
                        } else {
                            Image(
                                painter = painterResource(id = R.drawable.focus_image),
                                contentDescription = stringResource(R.string.content_desc_focus),
                                modifier = Modifier
                                    .size(250.dp)
                                    .padding(bottom = 16.dp),
                                contentScale = ContentScale.Fit
                            )
                        }
                        
                        Spacer(modifier = Modifier.height(32.dp))
                        
                        Text(
                            text = stringResource(R.string.focus_mode_active),
                            style = MaterialTheme.typography.displaySmall,
                            fontWeight = FontWeight.Black,
                            color = MaterialTheme.colorScheme.error
                        )
                        
                        Spacer(modifier = Modifier.height(24.dp))

                        val message = lockState.message
                        if (!message.isNullOrBlank()) {
                            Text(
                                text = message,
                                style = MaterialTheme.typography.headlineSmall,
                                fontWeight = FontWeight.Medium,
                                textAlign = TextAlign.Center,
                                color = MaterialTheme.colorScheme.onSurface,
                                modifier = Modifier.padding(bottom = 16.dp)
                            )
                        }
                        
                        val timeMessage = if (
                            lockState.lockedUntil != null &&
                            lockState.lockedUntil != "none" &&
                            lockState.lockedUntil != "indefinite"
                        ) {
                            var formattedDate: String? = null
                            try {
                                val dt = ZonedDateTime.parse(lockState.lockedUntil)
                                val formatter = DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT)
                                formattedDate = dt.format(formatter)
                            } catch (e: Exception) {
                                // Fallback handled below
                            }
                            
                            if (formattedDate != null) {
                                stringResource(R.string.scheduled_until, formattedDate)
                            } else {
                                stringResource(R.string.scheduled_lock_active)
                            }
                        } else {
                            stringResource(R.string.locked_indefinitely)
                        }
                        
                        Text(
                            text = timeMessage,
                            style = MaterialTheme.typography.bodyLarge,
                            textAlign = TextAlign.Center,
                            lineHeight = 24.sp,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        
                        Spacer(modifier = Modifier.weight(1f))
                        
                        Text(
                            text = stringResource(R.string.focus_instructions),
                            style = MaterialTheme.typography.bodyMedium,
                            textAlign = TextAlign.Center,
                            color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.7f)
                        )
                    }
                }
            }
        }

        ContextCompat.registerReceiver(this, unlockReceiver, IntentFilter("com.vidi.android.UNLOCK"), ContextCompat.RECEIVER_NOT_EXPORTED)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        // Lock content and expiry come from the persisted authoritative snapshot.
    }

    override fun onResume() {
        super.onResume()
        WindowInsetsControllerCompat(window, window.decorView)
            .hide(WindowInsetsCompat.Type.systemBars())

        // On an unmanaged device this invokes Android's screen-pinning flow.
        // It is the strongest platform restriction available without device
        // owner provisioning, but the user can still unpin with the system
        // gesture/PIN.
        if (!pinningRequested) {
            pinningRequested = true
            try {
                startLockTask()
            } catch (_: IllegalStateException) {
                // The activity was no longer in a state where pinning could start.
            } catch (_: SecurityException) {
                // The ongoing full-screen notification remains as fallback.
            }
        }
    }

    private fun releaseLockScreen() {
        try {
            stopLockTask()
        } catch (_: IllegalArgumentException) {
            // The user may have declined or already exited screen pinning.
        } catch (_: IllegalStateException) {
            // The task is no longer pinned.
        } catch (_: SecurityException) {
            // The activity was not permitted to manage the lock-task state.
        }
        finish()
    }

    override fun onDestroy() {
        expiryJob?.cancel()
        super.onDestroy()
        unregisterReceiver(unlockReceiver)
    }
}
