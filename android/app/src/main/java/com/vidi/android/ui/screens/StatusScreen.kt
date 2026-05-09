package com.vidi.android.ui.screens

import android.widget.Toast
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.work.WorkManager
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.CheckinRequestBody
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.util.DeviceInfo
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

@Composable
fun StatusScreen(onUnenroll: () -> Unit) {
    val context = LocalContext.current
    val coroutineScope = rememberCoroutineScope()
    val deviceStore = remember { DeviceStore(context) }
    
    val deviceId by deviceStore.deviceIdFlow.collectAsState(initial = null)
    val status by deviceStore.statusFlow.collectAsState(initial = "unknown")
    
    var isCheckingIn by remember { mutableStateOf(false) }

    fun performCheckin() {
        if (isCheckingIn) return
        isCheckingIn = true
        coroutineScope.launch {
            try {
                val body = CheckinRequestBody(
                    os_version = DeviceInfo.osVersion,
                    model = DeviceInfo.model,
                    name = DeviceInfo.deviceName
                )
                val response = withContext(Dispatchers.IO) {
                    ApiClient.api.checkin(body)
                }
                
                withContext(Dispatchers.Main) {
                    if (response.isSuccessful) {
                        val newStatus = response.body()?.data?.status
                        if (newStatus != null) {
                            deviceStore.saveStatus(newStatus)
                        }
                        Toast.makeText(context, "Check-in successful", Toast.LENGTH_SHORT).show()
                    } else if (response.code() == 404) {
                        Toast.makeText(context, "Device removed from server", Toast.LENGTH_LONG).show()
                        deviceStore.clear()
                        WorkManager.getInstance(context).cancelUniqueWork("heartbeat_worker")
                        onUnenroll()
                    } else {
                        Toast.makeText(context, "Check-in failed: ${response.code()}", Toast.LENGTH_SHORT).show()
                    }
                }
            } catch (e: Exception) {
                withContext(Dispatchers.Main) {
                    Toast.makeText(context, "Network error", Toast.LENGTH_SHORT).show()
                }
            } finally {
                isCheckingIn = false
            }
        }
    }

    fun handleUnenroll() {
        coroutineScope.launch {
            deviceStore.clear()
            WorkManager.getInstance(context).cancelUniqueWork("heartbeat_worker")
            withContext(Dispatchers.Main) {
                onUnenroll()
            }
        }
    }

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(24.dp),
        horizontalAlignment = Alignment.CenterHorizontally,
        verticalArrangement = Arrangement.Center
    ) {
        Text("Vidi Enrollment Status", style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
        
        Spacer(modifier = Modifier.height(32.dp))

        // Status Badge
        val (badgeColor, statusText) = when (status) {
            "active" -> Color(0xFF4CAF50) to "Active"
            "silent" -> Color(0xFFFFC107) to "Silent"
            "vpn_suspected" -> Color(0xFFF44336) to "Flagged"
            else -> Color.Gray to "Unknown"
        }

        Box(
            modifier = Modifier
                .background(badgeColor, CircleShape)
                .padding(horizontal = 16.dp, vertical = 8.dp)
        ) {
            Text(statusText, color = Color.White, fontWeight = FontWeight.Bold)
        }

        Spacer(modifier = Modifier.height(24.dp))

        Text("Device ID:", style = MaterialTheme.typography.bodySmall, color = Color.Gray)
        Text(deviceId ?: "Not enrolled", style = MaterialTheme.typography.bodyMedium)

        Spacer(modifier = Modifier.height(48.dp))

        Button(
            onClick = { performCheckin() },
            enabled = !isCheckingIn,
            modifier = Modifier.fillMaxWidth()
        ) {
            if (isCheckingIn) {
                CircularProgressIndicator(modifier = Modifier.size(24.dp), color = MaterialTheme.colorScheme.onPrimary)
            } else {
                Text("Manual Check-in")
            }
        }

        Spacer(modifier = Modifier.height(16.dp))

        OutlinedButton(
            onClick = { handleUnenroll() },
            modifier = Modifier.fillMaxWidth()
        ) {
            Text("Unenroll", color = MaterialTheme.colorScheme.error)
        }
    }
}
