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
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.shadow
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.core.content.ContextCompat
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import androidx.lifecycle.lifecycleScope
import coil.compose.AsyncImage
import com.vidi.android.R
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.StoredLockState
import com.vidi.android.ui.theme.LocalVidiPalette
import com.vidi.android.ui.theme.StatusDot
import com.vidi.android.ui.theme.VidiMark
import com.vidi.android.ui.theme.VidiTheme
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

                if (!lockState.effectiveLocked) {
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
            VidiTheme {
                LockScreenContent(lockState)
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

private const val LOCK_IMAGE_SCREEN_FRACTION = 0.5f

@Composable
internal fun LockScreenContent(lockState: StoredLockState) {
    val palette = LocalVidiPalette.current
    val timeMessage = if (
        lockState.lockedUntil != null &&
        lockState.lockedUntil != "none" &&
        lockState.lockedUntil != "indefinite"
    ) {
        val formattedDate = try {
            ZonedDateTime.parse(lockState.lockedUntil)
                .format(DateTimeFormatter.ofLocalizedDateTime(FormatStyle.SHORT))
        } catch (e: Exception) {
            null
        }
        if (formattedDate != null) {
            stringResource(R.string.scheduled_until, formattedDate)
        } else {
            stringResource(R.string.scheduled_lock_active)
        }
    } else {
        stringResource(R.string.locked_indefinitely)
    }

    val configuration = LocalConfiguration.current
    Surface(modifier = Modifier.fillMaxSize(), color = palette.canvas) {
        if (configuration.screenWidthDp > configuration.screenHeightDp) {
            // Landscape tablets: the image fills the left half of the screen
            // and the text sits beside it.
            Row(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(horizontal = 36.dp, vertical = 28.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                LockImage(lockState.imageUrl, Modifier.weight(1f).fillMaxHeight())
                Spacer(modifier = Modifier.width(36.dp))
                Column(
                    modifier = Modifier.weight(1f),
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    VidiMark(size = 40.dp)
                    Spacer(modifier = Modifier.height(28.dp))
                    LockText(timeMessage = timeMessage, message = lockState.message)
                }
            }
        } else {
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .padding(horizontal = 28.dp, vertical = 36.dp),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.Center,
            ) {
                VidiMark(size = 40.dp)
                Spacer(modifier = Modifier.height(24.dp))
                // The image takes half the screen height, shrinking only when a
                // long message would otherwise push the text off the screen.
                LockImage(
                    lockState.imageUrl,
                    Modifier
                        .weight(1f, fill = false)
                        .fillMaxWidth()
                        .height(configuration.screenHeightDp.dp * LOCK_IMAGE_SCREEN_FRACTION),
                )
                Spacer(modifier = Modifier.height(28.dp))
                LockText(timeMessage = timeMessage, message = lockState.message)
            }
        }
    }
}

@Composable
private fun LockImage(imageUrl: String?, modifier: Modifier) {
    val imageModifier = modifier
        .shadow(20.dp, RoundedCornerShape(26.dp), clip = false)
        .clip(RoundedCornerShape(26.dp))
    if (!imageUrl.isNullOrBlank()) {
        AsyncImage(
            model = imageUrl,
            contentDescription = stringResource(R.string.content_desc_lock_image),
            placeholder = painterResource(id = R.drawable.focus_image),
            error = painterResource(id = R.drawable.focus_image),
            modifier = imageModifier,
            contentScale = ContentScale.Crop,
        )
    } else {
        Image(
            painter = painterResource(id = R.drawable.focus_image),
            contentDescription = stringResource(R.string.content_desc_focus),
            modifier = imageModifier,
            contentScale = ContentScale.Crop,
        )
    }
}

@Composable
private fun LockText(timeMessage: String, message: String?) {
    val palette = LocalVidiPalette.current
    Column(horizontalAlignment = Alignment.CenterHorizontally) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            StatusDot(color = palette.accent, pulse = true, size = 10.dp)
            Text(
                text = timeMessage,
                style = MaterialTheme.typography.labelLarge,
                color = palette.muted,
            )
        }
        Spacer(modifier = Modifier.height(8.dp))
        Text(
            text = stringResource(R.string.focus_mode_active),
            style = MaterialTheme.typography.displayMedium,
            textAlign = TextAlign.Center,
        )

        if (!message.isNullOrBlank()) {
            Spacer(modifier = Modifier.height(14.dp))
            Text(
                text = message,
                style = MaterialTheme.typography.bodyLarge,
                textAlign = TextAlign.Center,
                color = palette.ink,
            )
        }

        Spacer(modifier = Modifier.height(28.dp))

        Row(verticalAlignment = Alignment.CenterVertically) {
            Icon(
                Icons.Filled.Lock,
                contentDescription = null,
                tint = palette.muted,
                modifier = Modifier.size(18.dp),
            )
            Spacer(modifier = Modifier.width(8.dp))
            Text(
                text = stringResource(R.string.focus_instructions),
                style = MaterialTheme.typography.bodyMedium,
                color = palette.muted,
            )
        }
    }
}
