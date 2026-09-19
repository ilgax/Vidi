package com.vidi.android.ui.screens

import android.Manifest
import android.app.NotificationManager
import android.app.admin.DevicePolicyManager
import android.content.ComponentName
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.provider.Settings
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
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.compose.ui.platform.LocalLifecycleOwner
import com.vidi.android.R
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.DiagnosticActivity
import com.vidi.android.ui.DeviceIdDisplayPolicy
import com.vidi.android.ui.FullScreenIntentPolicy
import com.vidi.android.ui.LockAlertReadinessPolicy
import com.vidi.android.ui.LockAlertSettingsPolicy
import com.vidi.android.worker.VidiVpnService
import com.vidi.android.worker.VidiAdminReceiver
import com.vidi.android.worker.HeartbeatWorker
import com.vidi.android.worker.NotificationAccessChecker
import com.vidi.android.worker.NotificationAccessPolicy
import com.vidi.android.worker.ProtectionHealthCollector
import com.vidi.android.worker.OverlayAccessPolicy
import com.vidi.android.worker.UsageAccessChecker
import com.vidi.android.worker.UsageAccessPolicy
import com.vidi.android.worker.AccessibilityAccess

internal fun shouldShowMonitoringAction(
    isEnrolled: Boolean,
    vpnConnected: Boolean,
): Boolean = isEnrolled && !vpnConnected

/**
 * DNS protection is unhealthy exactly when the server-derived dns_status is
 * degraded. The top badge uses the same input, so a "Degraded protection"
 * badge can never coexist with an all-green protection list.
 */
internal fun dnsProtectionDegraded(dnsStatus: String?): Boolean = dnsStatus == "degraded"

@Composable
fun StatusScreen(onNavigateToEnroll: () -> Unit) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val deviceStore = remember { DeviceStore(context) }
    
    val deviceId by deviceStore.deviceIdFlow.collectAsState(initial = null)
    val dnsStatus by deviceStore.dnsStatusFlow.collectAsState(initial = "unknown")
    val devPortalBlocked by deviceStore.devPortalBlockedFlow.collectAsState(initial = false)
    val vpnConnected by VidiVpnService.connectionState.collectAsState()
    
    // Easter Egg Logic
    var tapCount by remember { mutableStateOf(0) }
    var lastTapTime by remember { mutableLongStateOf(0L) }

    val isEnrolled = !deviceId.isNullOrEmpty()
    var accessibilityEnabled by remember { mutableStateOf(AccessibilityAccess.state(context) == "enabled") }
    var showAccessibilityDisclosure by remember { mutableStateOf(false) }
    val accessibilitySettingsLauncher = rememberLauncherForActivityResult(
        ActivityResultContracts.StartActivityForResult(),
    ) {
        accessibilityEnabled = AccessibilityAccess.state(context) == "enabled"
        if (isEnrolled) HeartbeatWorker.triggerNow(context.applicationContext)
    }
    if (showAccessibilityDisclosure) {
        LaunchedEffect(Unit) {
            AccessibilityAccess.presented(context)
            if (isEnrolled) HeartbeatWorker.triggerNow(context.applicationContext)
        }
        AlertDialog(
            onDismissRequest = { showAccessibilityDisclosure = false },
            title = { Text(stringResource(R.string.accessibility_access_title)) },
            text = {
                Text(
                    stringResource(R.string.accessibility_disclosure),
                    modifier = Modifier.verticalScroll(rememberScrollState()),
                )
            },
            confirmButton = {
                TextButton(onClick = {
                    showAccessibilityDisclosure = false
                    AccessibilityAccess.settingsIntent(consented = true)?.let(accessibilitySettingsLauncher::launch)
                }) { Text(stringResource(R.string.accessibility_enable)) }
            },
            dismissButton = {
                TextButton(onClick = { showAccessibilityDisclosure = false }) {
                    Text(stringResource(R.string.accessibility_not_now))
                }
            },
        )
    }

    fun isDeviceAdminActive(): Boolean {
        val manager =
            context.getSystemService(android.content.Context.DEVICE_POLICY_SERVICE) as
                DevicePolicyManager
        return manager.isAdminActive(ComponentName(context, VidiAdminReceiver::class.java))
    }

    fun currentPrivateDnsMode(): String =
        ProtectionHealthCollector.privateDnsState(
            Settings.Global.getString(context.contentResolver, "private_dns_mode"),
        )

    var deviceAdminActive by remember { mutableStateOf(isDeviceAdminActive()) }
    var privateDnsMode by remember { mutableStateOf(currentPrivateDnsMode()) }
    var usageAccessAllowed by remember {
        mutableStateOf(UsageAccessChecker(context).state() == "allowed")
    }
    var overlayPermissionAllowed by remember {
        mutableStateOf(android.provider.Settings.canDrawOverlays(context))
    }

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

    var notificationAccessAllowed by remember {
        mutableStateOf(NotificationAccessChecker(context).isEnabled())
    }
    val notificationAccessSettingsLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        notificationAccessAllowed = NotificationAccessChecker(context).isEnabled()
        if (isEnrolled) HeartbeatWorker.triggerNow(context.applicationContext)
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

    val deviceAdminSettingsLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        deviceAdminActive = isDeviceAdminActive()
    }
    val privateDnsSettingsLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        privateDnsMode = currentPrivateDnsMode()
    }
    val usageAccessSettingsLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        usageAccessAllowed = UsageAccessChecker(context).state() == "allowed"
        if (isEnrolled) HeartbeatWorker.triggerNow(context.applicationContext)
    }
    val overlaySettingsLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        overlayPermissionAllowed = Settings.canDrawOverlays(context)
        if (isEnrolled) HeartbeatWorker.triggerNow(context.applicationContext)
    }

    DisposableEffect(lifecycleOwner, isEnrolled) {
        val observer = LifecycleEventObserver { _, event ->
            if (event == Lifecycle.Event.ON_RESUME) {
                accessibilityEnabled = AccessibilityAccess.state(context) == "enabled"
                notificationPermissionAllowed = hasNotificationPermission()
                notificationAccessAllowed = NotificationAccessChecker(context).isEnabled()
                fullScreenIntentAllowed = canUseFullScreenIntent()
                deviceAdminActive = isDeviceAdminActive()
                privateDnsMode = currentPrivateDnsMode()
                usageAccessAllowed = UsageAccessChecker(context).state() == "allowed"
                overlayPermissionAllowed = Settings.canDrawOverlays(context)
                if (isEnrolled) {
                    HeartbeatWorker.triggerNow(context.applicationContext)
                }
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }

    // VPN consent handled via registerForActivityResult
    val vpnConsentLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult()
    ) { result ->
        if (result.resultCode == android.app.Activity.RESULT_OK) {
            VidiVpnService.startMonitoring(context)
            Toast.makeText(context, context.getString(R.string.monitoring_starting), Toast.LENGTH_SHORT).show()
        } else {
            Toast.makeText(
                context,
                context.getString(R.string.vpn_consent_denied),
                Toast.LENGTH_SHORT,
            ).show()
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
                VidiVpnService.startMonitoring(context)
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
                        // The dev portal is server-authorized; when a dev-role
                        // account blocks it for this device, the entry point is
                        // hidden and the server also rejects the auth calls.
                        if (!devPortalBlocked) {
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
                        when (dnsStatus) {
                            "active" -> Color(0xFF4CAF50) to stringResource(R.string.status_active)
                            "silent" -> Color(0xFFFFC107) to stringResource(R.string.status_silent)
                            "degraded" -> Color(0xFFF44336) to stringResource(R.string.status_degraded)
                            else -> Color.Gray to stringResource(R.string.status_monitoring)
                        }
                    }

                Box(
                    modifier = Modifier
                        .background(badgeColor, CircleShape)
                        .padding(horizontal = 20.dp, vertical = 8.dp)
                ) {
                    Text(statusText, color = Color.White, fontWeight = FontWeight.Bold, style = MaterialTheme.typography.bodyLarge)
                }
                Spacer(modifier = Modifier.height(16.dp))
                ElevatedCard(modifier = Modifier.fillMaxWidth()) {
                    Column(modifier = Modifier.padding(16.dp)) {
                        Text(
                            stringResource(R.string.protection_health_title),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.Bold,
                        )
                        Spacer(modifier = Modifier.height(8.dp))
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_vpn),
                            healthy = vpnConnected,
                        )
                        // DNS protection is a distinct check from System
                        // Private DNS below: red exactly when the server
                        // derived dns_status is degraded, so the top badge
                        // ("Degraded protection") can never contradict every
                        // visible row.
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_dns),
                            healthy = !dnsProtectionDegraded(dnsStatus),
                            detail = if (dnsProtectionDegraded(dnsStatus)) {
                                stringResource(R.string.dns_protection_degraded_detail)
                            } else {
                                stringResource(R.string.dns_protection_monitored_detail)
                            },
                        )
                        AlwaysOnVpnSetup()
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_device_admin),
                            healthy = deviceAdminActive,
                            onRepair = if (!deviceAdminActive) {
                                {
                                    val component =
                                        ComponentName(context, VidiAdminReceiver::class.java)
                                    deviceAdminSettingsLauncher.launch(
                                        Intent(DevicePolicyManager.ACTION_ADD_DEVICE_ADMIN).apply {
                                            putExtra(
                                                DevicePolicyManager.EXTRA_DEVICE_ADMIN,
                                                component,
                                            )
                                            putExtra(
                                                DevicePolicyManager.EXTRA_ADD_EXPLANATION,
                                                context.getString(R.string.device_admin_explanation),
                                            )
                                        },
                                    )
                                }
                            } else {
                                null
                            },
                        )
                        ProtectionCheckRow(
                            label = stringResource(R.string.accessibility_access_title),
                            healthy = accessibilityEnabled,
                            onRepair = if (!accessibilityEnabled) {
                                { showAccessibilityDisclosure = true }
                            } else null,
                        )
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_notifications),
                            healthy = notificationPermissionAllowed,
                        )
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_notification_blocking),
                            healthy = notificationAccessAllowed,
                            detail = if (notificationAccessAllowed) {
                                null
                            } else {
                                stringResource(R.string.notification_access_required)
                            },
                            onRepair = if (!notificationAccessAllowed) {
                                {
                                    notificationAccessSettingsLauncher.launch(
                                        NotificationAccessPolicy.settingsIntent(context),
                                    )
                                }
                            } else {
                                null
                            },
                        )
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_full_screen),
                            healthy = fullScreenIntentAllowed,
                        )
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_private_dns),
                            healthy = privateDnsMode == "off",
                            detail = if (privateDnsMode == "off") {
                                null
                            } else {
                                stringResource(R.string.private_dns_off_required)
                            },
                            onRepair = if (privateDnsMode != "off") {
                                {
                                    privateDnsSettingsLauncher.launch(
                                        Intent("android.settings.PRIVATE_DNS_SETTINGS"),
                                    )
                                }
                            } else {
                                null
                            },
                        )
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_usage_access),
                            healthy = usageAccessAllowed,
                            detail = if (usageAccessAllowed) {
                                null
                            } else {
                                stringResource(R.string.usage_access_required)
                            },
                            onRepair = if (!usageAccessAllowed) {
                                {
                                    usageAccessSettingsLauncher.launch(
                                        UsageAccessPolicy.settingsIntent(context),
                                    )
                                }
                            } else {
                                null
                            },
                        )
                        ProtectionCheckRow(
                            label = stringResource(R.string.protection_overlay),
                            healthy = overlayPermissionAllowed,
                            detail = if (overlayPermissionAllowed) {
                                null
                            } else {
                                stringResource(R.string.overlay_permission_required)
                            },
                            onRepair = if (!overlayPermissionAllowed) {
                                {
                                    overlaySettingsLauncher.launch(OverlayAccessPolicy.settingsIntent(context))
                                }
                            } else {
                                null
                            },
                        )
                    }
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

            if (shouldShowMonitoringAction(isEnrolled, vpnConnected)) {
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
                            VidiVpnService.startMonitoring(context)
                            Toast.makeText(
                                context,
                                context.getString(R.string.monitoring_starting),
                                Toast.LENGTH_SHORT,
                            ).show()
                        }
                    },
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 32.dp),
                ) {
                    Text(stringResource(R.string.enable_monitoring_vpn))
                }
            } else if (!isEnrolled) {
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
                    DeviceIdDisplayPolicy.compact(deviceId ?: stringResource(R.string.unassigned)),
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant.copy(alpha = 0.8f),
                    fontFamily = androidx.compose.ui.text.font.FontFamily.Monospace,
                    fontSize = 10.sp
                )
            }
        }
    }
}

@Composable
private fun ProtectionCheckRow(
    label: String,
    healthy: Boolean,
    detail: String? = null,
    onRepair: (() -> Unit)? = null,
) {
    Row(
        modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Text(
            text = if (healthy) "✓" else "!",
            color = if (healthy) Color(0xFF2E7D32) else MaterialTheme.colorScheme.error,
            fontWeight = FontWeight.Bold,
            modifier = Modifier.width(24.dp),
        )
        Column(modifier = Modifier.weight(1f)) {
            Text(label, style = MaterialTheme.typography.bodyMedium)
            if (detail != null) {
                Text(
                    detail,
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        if (!healthy && onRepair != null) {
            TextButton(onClick = onRepair) {
                Text(stringResource(R.string.protection_repair))
            }
        }
    }
}
