package com.vidi.android.ui.screens

import android.Manifest
import android.app.NotificationManager
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.ContextCompat
import com.vidi.android.R
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.DiagnosticActivity
import com.vidi.android.ui.FullScreenIntentPolicy
import com.vidi.android.ui.LockAlertReadinessPolicy
import com.vidi.android.ui.LockAlertSettingsPolicy
import com.vidi.android.worker.VidiVpnService

@Composable
fun StatusScreen(onNavigateToEnroll: () -> Unit) {
    val context = LocalContext.current
    val deviceStore = remember { DeviceStore(context) }
    
    val deviceId by deviceStore.deviceIdFlow.collectAsState(initial = null)
    val status by deviceStore.statusFlow.collectAsState(initial = "unknown")
    val vpnConnected by VidiVpnService.connectionState.collectAsState()
    
    // Easter Egg Logic
    var tapCount by remember { mutableStateOf(0) }
    var lastTapTime by remember { mutableLongStateOf(0L) }

    val isEnrolled = !deviceId.isNullOrEmpty()

    fun hasNotificationPermission(): Boolean =
        Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU ||
            ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.POST_NOTIFICATIONS,
            ) == PackageManager.PERMISSION_GRANTED

    var notificationPermissionAllowed by remember {
        mutableStateOf(hasNotificationPermission())
    }
    val notificationSettingsLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult()
    ) {
        notificationPermissionAllowed = hasNotificationPermission()
    }

    fun canUseFullScreenIntent(): Boolean {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.UPSIDE_DOWN_CAKE) {
            return true
        }
        val manager = context.getSystemService(NotificationManager::class.java)
        return manager.canUseFullScreenIntent()
    }

    var fullScreenIntentAllowed by remember { mutableStateOf(canUseFullScreenIntent()) }
    val lockAlertsReady = LockAlertReadinessPolicy.isReady(
        Build.VERSION.SDK_INT,
        notificationPermissionAllowed,
        fullScreenIntentAllowed,
    )
    val fullScreenIntentSettingsLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult()
    ) {
        fullScreenIntentAllowed = canUseFullScreenIntent()
    }

    // VPN consent handled via registerForActivityResult
    val vpnConsentLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == android.app.Activity.RESULT_OK) {
            val intent = Intent(context, VidiVpnService::class.java)
            ContextCompat.startForegroundService(context, intent)
            Toast.makeText(context, context.getString(R.string.monitoring_starting), Toast.LENGTH_SHORT).show()
        } else {
            Toast.makeText(context, "VPN consent denied", Toast.LENGTH_SHORT).show()
        }
    }

    // Request POST_NOTIFICATIONS on Android 13+ before starting VPN
    val notificationPermissionLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission()
    ) { granted ->
        notificationPermissionAllowed = granted
        if (!granted) {
            Toast.makeText(
                context,
                context.getString(R.string.notification_permission_required),
                Toast.LENGTH_LONG,
            ).show()
        } else {
            val vpnIntent = android.net.VpnService.prepare(context)
            if (vpnIntent != null) {
                vpnConsentLauncher.launch(vpnIntent)
            } else {
                val intent = Intent(context, VidiVpnService::class.java)
                ContextCompat.startForegroundService(context, intent)
                Toast.makeText(
                    context,
                    context.getString(R.string.monitoring_starting),
                    Toast.LENGTH_SHORT,
                ).show()
            }
        }
    }

    Box(modifier = Modifier.fillMaxSize()) {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .verticalScroll(rememberScrollState())
                .padding(24.dp),
            horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Top
        ) {
            Spacer(modifier = Modifier.height(72.dp))

            // Focus Image in the center (Trigger for Easter Egg)
            Image(
                painter = painterResource(id = R.drawable.focus_image),
                contentDescription = stringResource(R.string.content_desc_focus),
                modifier = Modifier
                    .size(280.dp)
                    .padding(bottom = 16.dp)
                    .clickable(
                        interactionSource = remember { MutableInteractionSource() },
                        indication = null 
                    ) {
                        val currentTime = System.currentTimeMillis()
                        if (currentTime - lastTapTime < 500) {
                            tapCount++
                        } else {
                            tapCount = 1
                        }
                        lastTapTime = currentTime
                        
                        if (tapCount >= 10) {
                            tapCount = 0
                            context.startActivity(Intent(context, DiagnosticActivity::class.java))
                        }
                    },
                contentScale = ContentScale.Fit
            )

            Spacer(modifier = Modifier.height(32.dp))

            if (isEnrolled) {
                // Status Badge
                val (badgeColor, statusText) =
                    if (!vpnConnected) {
                        Color.Gray to stringResource(R.string.status_monitoring_paused)
                    } else {
                        when (status) {
                            "active" -> Color(0xFF4CAF50) to stringResource(R.string.status_active)
                            "silent" -> Color(0xFFFFC107) to stringResource(R.string.status_silent)
                            "vpn_suspected" -> Color(0xFFF44336) to stringResource(R.string.status_flagged)
                            else -> Color(0xFF4CAF50) to stringResource(R.string.status_monitoring)
                        }
                    }

                Box(
                    modifier = Modifier
                        .background(badgeColor, CircleShape)
                        .padding(horizontal = 20.dp, vertical = 8.dp)
                ) {
                    Text(statusText, color = Color.White, fontWeight = FontWeight.Bold, style = MaterialTheme.typography.bodyLarge)
                }
            } else {
                Text(
                    stringResource(R.string.device_not_enrolled),
                    color = Color.Gray,
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = FontWeight.Medium
                )
            }

            if (
                isEnrolled &&
                !lockAlertsReady &&
                LockAlertReadinessPolicy.requiresNotificationPermission(
                    Build.VERSION.SDK_INT,
                    notificationPermissionAllowed,
                )
            ) {
                Spacer(modifier = Modifier.height(16.dp))
                ElevatedCard(modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(16.dp)) {
                        Text(
                            stringResource(R.string.notification_permission_title),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.Bold,
                        )
                        Spacer(modifier = Modifier.height(4.dp))
                        Text(
                            stringResource(R.string.notification_permission_explanation),
                            style = MaterialTheme.typography.bodySmall,
                        )
                        Spacer(modifier = Modifier.height(12.dp))
                        Button(
                            onClick = {
                                val request = LockAlertSettingsPolicy.notification(
                                    context.packageName,
                                )
                                val intent = Intent(request.action)
                                request.extras.forEach { (key, value) ->
                                    intent.putExtra(key, value)
                                }
                                notificationSettingsLauncher.launch(intent)
                            },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(stringResource(R.string.notification_permission_action))
                        }
                    }
                }
            }

            if (
                isEnrolled &&
                !lockAlertsReady &&
                FullScreenIntentPolicy.requiresSettingsPrompt(
                    Build.VERSION.SDK_INT,
                    fullScreenIntentAllowed,
                )
            ) {
                Spacer(modifier = Modifier.height(16.dp))
                ElevatedCard(modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(16.dp)) {
                        Text(
                            stringResource(R.string.full_screen_intent_title),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.Bold,
                        )
                        Spacer(modifier = Modifier.height(4.dp))
                        Text(
                            stringResource(R.string.full_screen_intent_explanation),
                            style = MaterialTheme.typography.bodySmall,
                        )
                        Spacer(modifier = Modifier.height(12.dp))
                        Button(
                            onClick = {
                                val request = LockAlertSettingsPolicy.fullScreenIntent(
                                    context.packageName,
                                )
                                val intent = Intent(
                                    request.action,
                                    Uri.parse(requireNotNull(request.dataUri)),
                                )
                                fullScreenIntentSettingsLauncher.launch(intent)
                            },
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(stringResource(R.string.full_screen_intent_action))
                        }
                    }
                }
            }

            Spacer(modifier = Modifier.height(32.dp))

            if (isEnrolled) {
                Button(
                    onClick = {
                        notificationPermissionAllowed = hasNotificationPermission()
                        if (
                            LockAlertReadinessPolicy.requiresNotificationPermission(
                                Build.VERSION.SDK_INT,
                                notificationPermissionAllowed,
                            )
                        ) {
                            notificationPermissionLauncher.launch(
                                Manifest.permission.POST_NOTIFICATIONS,
                            )
                            return@Button
                        }
                        val vpnIntent = android.net.VpnService.prepare(context)
                        if (vpnIntent != null) {
                            vpnConsentLauncher.launch(vpnIntent)
                        } else {
                            val intent = Intent(context, VidiVpnService::class.java)
                            ContextCompat.startForegroundService(context, intent)
                            Toast.makeText(
                                context,
                                context.getString(R.string.monitoring_starting),
                                Toast.LENGTH_SHORT,
                            ).show()
                        }
                    },
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 32.dp),
                    enabled = !vpnConnected,
                ) {
                    Text(
                        stringResource(
                            if (vpnConnected) {
                                R.string.monitoring_active
                            } else {
                                R.string.enable_monitoring_vpn
                            },
                        ),
                    )
                }
            } else {
                Button(
                    onClick = onNavigateToEnroll,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Text(stringResource(R.string.enroll_device))
                }
            }

            Spacer(modifier = Modifier.height(16.dp))

            // Device ID at the very bottom
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                Text(
                    stringResource(R.string.device_id_label), 
                    style = MaterialTheme.typography.labelSmall, 
                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.6f)
                )
                Text(
                    deviceId ?: stringResource(R.string.unassigned), 
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.8f),
                    fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace,
                    fontSize = 10.sp
                )
            }
        }
    }
}
