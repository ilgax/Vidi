package com.vidi.android.ui.screens

import android.Manifest
import android.content.Intent
import android.content.pm.PackageManager
import android.os.Build
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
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
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.content.ContextCompat
import androidx.work.WorkManager
import com.vidi.android.R
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.DiagnosticActivity
import com.vidi.android.util.DeviceInfo
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
fun StatusScreen(onNavigateToEnroll: () -> Unit) {
    val context = LocalContext.current
    val coroutineScope = rememberCoroutineScope()
    val deviceStore = remember { DeviceStore(context) }
    
    val deviceId by deviceStore.deviceIdFlow.collectAsState(initial = null)
    val status by deviceStore.statusFlow.collectAsState(initial = "unknown")
    
    var isCheckingIn by remember { mutableStateOf(false) }

    // Easter Egg Logic
    var tapCount by remember { mutableStateOf(0) }
    var lastTapTime by remember { mutableLongStateOf(0L) }

    val isEnrolled = !deviceId.isNullOrEmpty()

    // VPN consent handled via registerForActivityResult
    val vpnConsentLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == android.app.Activity.RESULT_OK) {
            val intent = Intent(context, com.vidi.android.worker.VidiVpnService::class.java)
            ContextCompat.startForegroundService(context, intent)
            Toast.makeText(context, context.getString(R.string.monitoring_started), Toast.LENGTH_SHORT).show()
        } else {
            Toast.makeText(context, "VPN consent denied", Toast.LENGTH_SHORT).show()
        }
    }

    // Request POST_NOTIFICATIONS on Android 13+ before starting VPN
    val notificationPermissionLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission()
    ) { granted ->
        val vpnIntent = android.net.VpnService.prepare(context)
        if (vpnIntent != null) {
            vpnConsentLauncher.launch(vpnIntent)
        } else {
            val intent = Intent(context, com.vidi.android.worker.VidiVpnService::class.java)
            ContextCompat.startForegroundService(context, intent)
            Toast.makeText(context, context.getString(R.string.monitoring_started), Toast.LENGTH_SHORT).show()
        }
    }

    Box(modifier = Modifier.fillMaxSize()) {
        Column(
            modifier = Modifier
                .fillMaxSize()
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
                val (badgeColor, statusText) = when (status) {
                    "active" -> Color(0xFF4CAF50) to stringResource(R.string.status_active)
                    "silent" -> Color(0xFFFFC107) to stringResource(R.string.status_silent)
                    "vpn_suspected" -> Color(0xFFF44336) to stringResource(R.string.status_flagged)
                    else -> Color.Gray to stringResource(R.string.status_monitoring)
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

            Spacer(modifier = Modifier.weight(1f))

            if (isEnrolled) {
                Button(
                    onClick = {
                        if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.TIRAMISU) {
                            val granted = ContextCompat.checkSelfPermission(
                                context,
                                Manifest.permission.POST_NOTIFICATIONS
                            ) == PackageManager.PERMISSION_GRANTED
                            if (!granted) {
                                notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
                                return@Button
                            }
                        }
                        val vpnIntent = android.net.VpnService.prepare(context)
                        if (vpnIntent != null) {
                            vpnConsentLauncher.launch(vpnIntent)
                        } else {
                            val intent = Intent(context, com.vidi.android.worker.VidiVpnService::class.java)
                            ContextCompat.startForegroundService(context, intent)
                            Toast.makeText(context, context.getString(R.string.monitoring_started), Toast.LENGTH_SHORT).show()
                        }
                    },
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 32.dp)
                ) {
                    Text(stringResource(R.string.enable_monitoring_vpn))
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
