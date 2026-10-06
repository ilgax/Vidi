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
import androidx.compose.animation.Crossfade
import androidx.compose.animation.animateContentSize
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Warning
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import kotlinx.coroutines.launch
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.ui.semantics.Role
import androidx.compose.foundation.selection.toggleable
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.layout.Layout
import androidx.compose.ui.layout.Placeable
import androidx.compose.ui.layout.layoutId
import androidx.compose.ui.unit.Constraints
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.draw.shadow
import androidx.compose.ui.layout.ContentScale
import coil.compose.AsyncImage
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.font.FontFamily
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
import com.vidi.android.ui.theme.LocalVidiPalette
import com.vidi.android.ui.theme.Reveal
import com.vidi.android.ui.theme.StatusDot
import com.vidi.android.ui.theme.VidiCard
import com.vidi.android.ui.theme.VidiMark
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
    val homeImageUrl by deviceStore.homeImageUrlFlow.collectAsState(initial = null)
    val fullTunnelEnabled by deviceStore.fullTunnelFlow.collectAsState(initial = false)
    val coroutineScope = rememberCoroutineScope()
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

    val alwaysOnState = rememberAlwaysOnState()

    fun launchDeviceAdminSetup() {
        val component = ComponentName(context, VidiAdminReceiver::class.java)
        deviceAdminSettingsLauncher.launch(
            Intent(DevicePolicyManager.ACTION_ADD_DEVICE_ADMIN).apply {
                putExtra(DevicePolicyManager.EXTRA_DEVICE_ADMIN, component)
                putExtra(
                    DevicePolicyManager.EXTRA_ADD_EXPLANATION,
                    context.getString(R.string.device_admin_explanation),
                )
            },
        )
    }

    // DNS protection is a distinct check from System Private DNS: red exactly
    // when the server-derived dns_status is degraded, so the status headline
    // can never contradict every visible row.
    val checks = listOf(
        ProtectionCheck(
            label = stringResource(R.string.protection_vpn),
            healthy = vpnConnected,
        ),
        ProtectionCheck(
            label = stringResource(R.string.protection_dns),
            healthy = !dnsProtectionDegraded(dnsStatus),
            detail = if (dnsProtectionDegraded(dnsStatus)) {
                stringResource(R.string.dns_protection_degraded_detail)
            } else {
                stringResource(R.string.dns_protection_monitored_detail)
            },
        ),
        alwaysOnCheck(alwaysOnState) { context.startActivity(Intent(Settings.ACTION_VPN_SETTINGS)) },
        ProtectionCheck(
            label = stringResource(R.string.protection_device_admin),
            healthy = deviceAdminActive,
            onRepair = if (!deviceAdminActive) ::launchDeviceAdminSetup else null,
        ),
        ProtectionCheck(
            label = stringResource(R.string.accessibility_access_title),
            healthy = accessibilityEnabled,
            onRepair = if (!accessibilityEnabled) {
                { showAccessibilityDisclosure = true }
            } else null,
        ),
        ProtectionCheck(
            label = stringResource(R.string.protection_notifications),
            healthy = notificationPermissionAllowed,
            detail = if (notificationPermissionAllowed) null else stringResource(R.string.notification_permission_explanation),
            onRepair = if (
                !lockAlertsReady &&
                LockAlertReadinessPolicy.requiresNotificationPermission(Build.VERSION.SDK_INT, notificationPermissionAllowed)
            ) {
                {
                    val request = LockAlertSettingsPolicy.notification(context.packageName)
                    val intent = Intent(request.action)
                    request.extras.forEach { (key, value) -> intent.putExtra(key, value) }
                    notificationSettingsLauncher.launch(intent)
                }
            } else null,
        ),
        ProtectionCheck(
            label = stringResource(R.string.protection_notification_blocking),
            healthy = notificationAccessAllowed,
            detail = if (notificationAccessAllowed) null else stringResource(R.string.notification_access_required),
            onRepair = if (!notificationAccessAllowed) {
                { notificationAccessSettingsLauncher.launch(NotificationAccessPolicy.settingsIntent(context)) }
            } else null,
        ),
        ProtectionCheck(
            label = stringResource(R.string.protection_full_screen),
            healthy = fullScreenIntentAllowed,
            detail = if (fullScreenIntentAllowed) null else stringResource(R.string.full_screen_intent_explanation),
            onRepair = if (
                !lockAlertsReady &&
                FullScreenIntentPolicy.requiresSettingsPrompt(Build.VERSION.SDK_INT, fullScreenIntentAllowed)
            ) {
                {
                    val request = LockAlertSettingsPolicy.fullScreenIntent(context.packageName)
                    fullScreenIntentSettingsLauncher.launch(Intent(request.action, Uri.parse(requireNotNull(request.dataUri))))
                }
            } else null,
        ),
        ProtectionCheck(
            label = stringResource(R.string.protection_private_dns),
            healthy = privateDnsMode == "off",
            detail = if (privateDnsMode == "off") null else stringResource(R.string.private_dns_off_required),
            onRepair = if (privateDnsMode != "off") {
                { privateDnsSettingsLauncher.launch(Intent("android.settings.PRIVATE_DNS_SETTINGS")) }
            } else null,
        ),
        ProtectionCheck(
            label = stringResource(R.string.protection_usage_access),
            healthy = usageAccessAllowed,
            detail = if (usageAccessAllowed) null else stringResource(R.string.usage_access_required),
            onRepair = if (!usageAccessAllowed) {
                { usageAccessSettingsLauncher.launch(UsageAccessPolicy.settingsIntent(context)) }
            } else null,
        ),
        ProtectionCheck(
            label = stringResource(R.string.protection_overlay),
            healthy = overlayPermissionAllowed,
            detail = if (overlayPermissionAllowed) null else stringResource(R.string.overlay_permission_required),
            onRepair = if (!overlayPermissionAllowed) {
                { overlaySettingsLauncher.launch(OverlayAccessPolicy.settingsIntent(context)) }
            } else null,
        ),
    )

    fun startMonitoring() {
        notificationPermissionAllowed = hasNotificationPermission()
        if (
            LockAlertReadinessPolicy.requiresNotificationPermission(
                Build.VERSION.SDK_INT,
                notificationPermissionAllowed,
            )
        ) {
            notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
            return
        }
        val vpnIntent = android.net.VpnService.prepare(context)
        if (vpnIntent != null) {
            vpnConsentLauncher.launch(vpnIntent)
        } else {
            VidiVpnService.startMonitoring(context)
            Toast.makeText(context, context.getString(R.string.monitoring_starting), Toast.LENGTH_SHORT).show()
        }
    }

    StatusLayout(
        isEnrolled = isEnrolled,
        vpnConnected = vpnConnected,
        dnsStatus = dnsStatus,
        checks = checks,
        deviceId = deviceId,
        homeImageUrl = homeImageUrl,
        fullTunnelEnabled = fullTunnelEnabled,
        onFullTunnelChange = { enabled ->
            coroutineScope.launch { deviceStore.saveFullTunnel(enabled) }
        },
        onNavigateToEnroll = onNavigateToEnroll,
        onStartMonitoring = ::startMonitoring,
        onFocusTap = {
            // The dev portal is server-authorized; when a dev-role account
            // blocks it for this device, the entry point is hidden and the
            // server also rejects the auth calls.
            if (!devPortalBlocked) {
                val currentTime = System.currentTimeMillis()
                tapCount = if (currentTime - lastTapTime < 500) tapCount + 1 else 1
                lastTapTime = currentTime
                if (tapCount >= 10) {
                    tapCount = 0
                    context.startActivity(Intent(context, DiagnosticActivity::class.java))
                }
            }
        },
    )
}

/**
 * Stateless status layout. [StatusScreen] owns the permission state and
 * launchers; this only renders it, so every state can be previewed.
 */
@Composable
internal fun StatusLayout(
    isEnrolled: Boolean,
    vpnConnected: Boolean,
    dnsStatus: String?,
    checks: List<ProtectionCheck>,
    deviceId: String?,
    onNavigateToEnroll: () -> Unit,
    onStartMonitoring: () -> Unit,
    onFocusTap: () -> Unit,
    homeImageUrl: String? = null,
    fullTunnelEnabled: Boolean = false,
    onFullTunnelChange: ((Boolean) -> Unit)? = null,
) {
    val palette = LocalVidiPalette.current
    BoxWithConstraints(Modifier.fillMaxSize()) {
        // The motivation image takes whatever height is left, so a healthy
        // device fits on one screen; the page only scrolls when the
        // checklist needs more room than the image's minimum leaves.
        FitToViewport(
            viewportHeight = maxHeight,
            verticalPadding = 36.dp,
            modifier = Modifier
                .verticalScroll(rememberScrollState())
                .padding(horizontal = 22.dp, vertical = 18.dp),
        ) {
            Reveal {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    VidiMark(size = 36.dp)
                    Spacer(Modifier.width(10.dp))
                    Text(stringResource(R.string.app_name), style = MaterialTheme.typography.headlineSmall)
                }
            }
            Spacer(Modifier.height(30.dp))

            if (!isEnrolled) {
                Reveal(60) {
                    Column {
                        Text(stringResource(R.string.welcome_title), style = MaterialTheme.typography.displaySmall)
                        Spacer(Modifier.height(10.dp))
                        Text(
                            stringResource(R.string.welcome_subtitle),
                            style = MaterialTheme.typography.bodyLarge,
                            color = palette.muted,
                        )
                    }
                }
                Spacer(Modifier.height(24.dp))
                Reveal(120) {
                    Button(
                        onClick = onNavigateToEnroll,
                        modifier = Modifier.fillMaxWidth().height(58.dp),
                    ) {
                        Text(stringResource(R.string.enroll_device), style = MaterialTheme.typography.titleMedium)
                    }
                }
                Spacer(Modifier.height(24.dp))
                Box(Modifier.layoutId(FocusSlot)) {
                    Reveal(180) { FocusCard(imageUrl = null, onTap = onFocusTap) }
                }
            } else {
                val issues = checks.filterNot { it.healthy }
                val (dotColor, statusText) =
                    if (!vpnConnected) {
                        palette.muted to stringResource(R.string.status_monitoring_paused)
                    } else {
                        when (dnsStatus) {
                            "active" -> palette.success to stringResource(R.string.status_active)
                            "silent" -> palette.attention to stringResource(R.string.status_silent)
                            "degraded" -> palette.danger to stringResource(R.string.status_degraded)
                            else -> palette.muted to stringResource(R.string.status_monitoring)
                        }
                    }
                val (title, subtitle) = when {
                    !vpnConnected -> R.string.status_title_paused to R.string.status_subtitle_paused
                    issues.isEmpty() -> R.string.status_title_protected to R.string.status_subtitle_protected
                    else -> R.string.status_title_attention to R.string.status_subtitle_attention
                }

                Reveal(60) {
                    Column {
                        Row(verticalAlignment = Alignment.CenterVertically) {
                            StatusDot(color = dotColor, pulse = vpnConnected, size = 10.dp)
                            Text(
                                statusText,
                                style = MaterialTheme.typography.labelMedium,
                                color = palette.muted,
                            )
                        }
                        Spacer(Modifier.height(6.dp))
                        Crossfade(targetState = title, label = "status-title") { resource ->
                            Text(stringResource(resource), style = MaterialTheme.typography.displaySmall)
                        }
                        Spacer(Modifier.height(8.dp))
                        Text(
                            stringResource(subtitle),
                            style = MaterialTheme.typography.bodyLarge,
                            color = palette.muted,
                        )
                    }
                }

                if (shouldShowMonitoringAction(true, vpnConnected)) {
                    Spacer(Modifier.height(22.dp))
                    Reveal(100) {
                        Button(
                            onClick = onStartMonitoring,
                            modifier = Modifier.fillMaxWidth().height(58.dp),
                        ) {
                            Text(stringResource(R.string.enable_monitoring_vpn), style = MaterialTheme.typography.titleMedium)
                        }
                    }
                }

                Spacer(Modifier.height(22.dp))
                Reveal(160) { ChecksCard(checks) }
                if (onFullTunnelChange != null) {
                    Spacer(Modifier.height(16.dp))
                    Reveal(190) { FullTunnelCard(fullTunnelEnabled, onFullTunnelChange) }
                }
                Spacer(Modifier.height(22.dp))
                Box(Modifier.layoutId(FocusSlot)) {
                    Reveal(220) { FocusCard(imageUrl = homeImageUrl, onTap = onFocusTap) }
                }
            }

            Spacer(Modifier.height(28.dp))
            Column(Modifier.fillMaxWidth(), horizontalAlignment = Alignment.CenterHorizontally) {
                Text(
                    stringResource(R.string.device_id_label),
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.muted.copy(alpha = 0.7f),
                )
                Text(
                    DeviceIdDisplayPolicy.compact(deviceId ?: stringResource(R.string.unassigned)),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.muted,
                    fontFamily = FontFamily.Monospace,
                    fontSize = 12.sp,
                )
            }
            Spacer(Modifier.height(12.dp))
        }
    }
}

internal data class ProtectionCheck(
    val label: String,
    val healthy: Boolean,
    val detail: String? = null,
    val onRepair: (() -> Unit)? = null,
)

private object FocusSlot

/**
 * Stacks its children like a Column and gives the child tagged with
 * [FocusSlot] the height left in the viewport, clamped between a readable
 * minimum and the height at which the image would fill the width.
 */
@Composable
private fun FitToViewport(
    viewportHeight: Dp,
    verticalPadding: Dp,
    modifier: Modifier = Modifier,
    minFlexibleHeight: Dp = 180.dp,
    content: @Composable () -> Unit,
) {
    Layout(content = content, modifier = modifier) { measurables, constraints ->
        val width = constraints.maxWidth
        val loose = Constraints(maxWidth = width)
        val flexIndex = measurables.indexOfFirst { it.layoutId == FocusSlot }
        val placeables = arrayOfNulls<Placeable>(measurables.size)
        measurables.forEachIndexed { index, measurable ->
            if (index != flexIndex) placeables[index] = measurable.measure(loose)
        }
        if (flexIndex >= 0) {
            val used = placeables.sumOf { it?.height ?: 0 }
            val remaining = viewportHeight.roundToPx() - verticalPadding.roundToPx() - used
            val widest = (width * FOCUS_MAX_WIDTH_FRACTION / FOCUS_ASPECT).toInt()
            val minimum = minOf(minFlexibleHeight.roundToPx(), widest)
            val height = remaining.coerceIn(minimum, widest)
            placeables[flexIndex] = measurables[flexIndex].measure(Constraints.fixed(width, height))
        }
        val total = placeables.sumOf { it!!.height }
        layout(width, total) {
            var y = 0
            placeables.forEach { placeable ->
                placeable!!.placeRelative(0, y)
                y += placeable.height
            }
        }
    }
}

private const val FOCUS_ASPECT = 0.683f
private const val FOCUS_MAX_WIDTH_FRACTION = 0.82f

/**
 * The student's motivation image: the teacher's home image once enrolled,
 * otherwise the bundled artwork. Ten quick taps open the diagnostics portal.
 */
@Composable
private fun FocusCard(imageUrl: String?, onTap: () -> Unit) {
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        val modifier = Modifier
            .fillMaxHeight()
            .aspectRatio(FOCUS_ASPECT, matchHeightConstraintsFirst = true)
            .shadow(18.dp, RoundedCornerShape(24.dp), clip = false)
            .clip(RoundedCornerShape(24.dp))
            .clickable(
                interactionSource = remember { MutableInteractionSource() },
                indication = null,
                onClick = onTap,
            )
        val bundled = painterResource(id = R.drawable.focus_image)
        if (imageUrl != null) {
            AsyncImage(
                model = imageUrl,
                contentDescription = stringResource(R.string.content_desc_focus),
                placeholder = bundled,
                error = bundled,
                modifier = modifier,
                contentScale = ContentScale.Crop,
            )
        } else {
            Image(
                painter = bundled,
                contentDescription = stringResource(R.string.content_desc_focus),
                modifier = modifier,
                contentScale = ContentScale.Crop,
            )
        }
    }
}

@Composable
private fun ChecksCard(checks: List<ProtectionCheck>) {
    val palette = LocalVidiPalette.current
    val issues = checks.filterNot { it.healthy }
    val ready = checks.filter { it.healthy }
    var showReady by remember { mutableStateOf(false) }
    val progress by animateFloatAsState(
        targetValue = if (checks.isEmpty()) 0f else ready.size.toFloat() / checks.size,
        animationSpec = tween(900),
        label = "checks-progress",
    )
    VidiCard(Modifier.fillMaxWidth()) {
        Column(Modifier.padding(horizontal = 20.dp, vertical = 20.dp).animateContentSize()) {
            Row(verticalAlignment = Alignment.Bottom) {
                Text(
                    stringResource(R.string.protection_health_title),
                    style = MaterialTheme.typography.titleLarge,
                    modifier = Modifier.weight(1f),
                )
                Text(
                    stringResource(R.string.checks_summary, ready.size, checks.size),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.muted,
                )
            }
            Spacer(Modifier.height(12.dp))
            LinearProgressIndicator(
                progress = { progress },
                modifier = Modifier.fillMaxWidth().height(6.dp).clip(CircleShape),
                color = if (issues.isEmpty()) palette.success else palette.attention,
                trackColor = palette.surfaceSubtle,
            )
            Spacer(Modifier.height(8.dp))
            issues.forEach { CheckRow(it) }
            if (showReady) {
                ready.forEach { CheckRow(it) }
            }
            if (ready.isNotEmpty()) {
                TextButton(onClick = { showReady = !showReady }, contentPadding = PaddingValues(0.dp)) {
                    Text(stringResource(if (showReady) R.string.checks_hide_ready else R.string.checks_show_all))
                }
            }
        }
    }
}

/** Full-tunnel switch: routes web traffic through Vidi to get past network blocks. */
@Composable
private fun FullTunnelCard(enabled: Boolean, onChange: (Boolean) -> Unit) {
    val palette = LocalVidiPalette.current
    VidiCard(Modifier.fillMaxWidth()) {
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .toggleable(value = enabled, role = Role.Switch, onValueChange = onChange)
                .padding(horizontal = 20.dp, vertical = 16.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f)) {
                Text(stringResource(R.string.full_tunnel_title), style = MaterialTheme.typography.titleSmall)
                Spacer(Modifier.height(2.dp))
                Text(
                    stringResource(R.string.full_tunnel_subtitle),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.muted,
                )
            }
            Spacer(Modifier.width(14.dp))
            Switch(checked = enabled, onCheckedChange = null)
        }
    }
}

@Composable
private fun CheckRow(check: ProtectionCheck) {
    val palette = LocalVidiPalette.current
    Row(
        modifier = Modifier.fillMaxWidth().padding(vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Box(
            modifier = Modifier
                .size(34.dp)
                .background(if (check.healthy) palette.successSoft else palette.attentionSoft, CircleShape),
            contentAlignment = Alignment.Center,
        ) {
            Icon(
                imageVector = if (check.healthy) Icons.Filled.Check else Icons.Filled.Warning,
                contentDescription = if (check.healthy) stringResource(R.string.check_ready) else null,
                tint = if (check.healthy) palette.success else palette.attention,
                modifier = Modifier.size(18.dp),
            )
        }
        Spacer(Modifier.width(14.dp))
        Column(Modifier.weight(1f)) {
            Text(check.label, style = MaterialTheme.typography.titleSmall)
            if (check.detail != null) {
                Text(check.detail, style = MaterialTheme.typography.bodySmall, color = palette.muted)
            }
        }
        if (!check.healthy && check.onRepair != null) {
            Spacer(Modifier.width(10.dp))
            FilledTonalButton(
                onClick = check.onRepair,
                contentPadding = PaddingValues(horizontal = 18.dp),
                modifier = Modifier.heightIn(min = 44.dp),
            ) {
                Text(stringResource(R.string.protection_repair))
            }
        }
    }
}
