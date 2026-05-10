package com.vidi.android.ui.screens

import android.content.Intent
import android.widget.Toast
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
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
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
                contentDescription = "Focus",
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
                    "active" -> Color(0xFF4CAF50) to "Active"
                    "silent" -> Color(0xFFFFC107) to "Silent"
                    "vpn_suspected" -> Color(0xFFF44336) to "Flagged"
                    else -> Color.Gray to "Monitoring"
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
                    "Device Not Enrolled",
                    color = Color.Gray,
                    style = MaterialTheme.typography.bodyLarge,
                    fontWeight = FontWeight.Medium
                )
            }

            Spacer(modifier = Modifier.weight(1f))

            if (isEnrolled) {
                Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    Button(
                        onClick = {
                            if (!isCheckingIn) {
                                isCheckingIn = true
                                coroutineScope.launch {
                                    try {
                                        val body = CheckinRequestBody(
                                            os_version = DeviceInfo.osVersion,
                                            model = DeviceInfo.model,
                                            name = DeviceInfo.deviceName
                                        )
                                        val response = withContext(Dispatchers.IO) { ApiClient.api.checkin(body) }
                                        if (response.isSuccessful) {
                                            response.body()?.data?.status?.let { deviceStore.saveStatus(it) }
                                            Toast.makeText(context, "Check-in successful", Toast.LENGTH_SHORT).show()
                                        } else if (response.code() == 404) {
                                            deviceStore.clear()
                                            onNavigateToEnroll()
                                        }
                                    } catch (e: Exception) {
                                        Toast.makeText(context, "Network error", Toast.LENGTH_SHORT).show()
                                    } finally {
                                        isCheckingIn = false
                                    }
                                }
                            }
                        },
                        enabled = !isCheckingIn,
                        modifier = Modifier.weight(1.5f)
                    ) {
                        if (isCheckingIn) {
                            CircularProgressIndicator(modifier = Modifier.size(20.dp), color = MaterialTheme.colorScheme.onPrimary, strokeWidth = 2.dp)
                        } else {
                            Text("Check-in")
                        }
                    }

                    OutlinedButton(
                        onClick = {
                            coroutineScope.launch {
                                deviceStore.clear()
                                WorkManager.getInstance(context).cancelUniqueWork("heartbeat_worker")
                                withContext(Dispatchers.Main) { onNavigateToEnroll() }
                            }
                        },
                        modifier = Modifier.weight(1f)
                    ) {
                        Text("Unenroll", color = MaterialTheme.colorScheme.error)
                    }
                }
            } else {
                Button(
                    onClick = onNavigateToEnroll,
                    modifier = Modifier.fillMaxWidth()
                ) {
                    Text("Enroll Device")
                }
            }

            Spacer(modifier = Modifier.height(16.dp))

            // Device ID at the very bottom
            Column(horizontalAlignment = Alignment.CenterHorizontally) {
                Text(
                    "Device ID", 
                    style = MaterialTheme.typography.labelSmall, 
                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.6f)
                )
                Text(
                    deviceId ?: "Unassigned", 
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.8f),
                    fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace,
                    fontSize = 10.sp
                )
            }
        }
    }
}
