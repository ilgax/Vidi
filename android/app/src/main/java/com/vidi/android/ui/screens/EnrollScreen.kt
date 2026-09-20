package com.vidi.android.ui.screens

import android.Manifest
import android.annotation.SuppressLint
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.net.VpnService
import android.os.Build
import android.provider.Settings
import android.util.Log
import android.widget.Toast
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.camera.core.CameraSelector
import androidx.camera.core.ImageAnalysis
import androidx.camera.core.ImageProxy
import androidx.camera.core.Preview
import androidx.camera.lifecycle.ProcessCameraProvider
import androidx.camera.view.PreviewView
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.KeyboardArrowDown
import androidx.compose.material.icons.filled.KeyboardArrowUp
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.core.content.ContextCompat
import androidx.lifecycle.LifecycleOwner
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.Constraints
import androidx.work.NetworkType
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import com.google.mlkit.vision.barcode.BarcodeScannerOptions
import com.google.mlkit.vision.barcode.BarcodeScanner
import com.google.mlkit.vision.barcode.BarcodeScanning
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.common.InputImage
import com.vidi.android.R
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.EnrollRequestBody
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockAlertReadinessPolicy
import com.vidi.android.util.DeviceInfo
import com.vidi.android.worker.HeartbeatWorker
import com.vidi.android.worker.IntegrityCoordinatorWorker
import com.vidi.android.worker.NotificationAccessChecker
import com.vidi.android.worker.NotificationAccessPolicy
import com.vidi.android.worker.OverlayAccessPolicy
import com.vidi.android.worker.UsageAccessChecker
import com.vidi.android.worker.UsageAccessPolicy
import com.vidi.android.worker.VidiVpnService
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.concurrent.Executors
import java.util.concurrent.ExecutorService
import java.util.concurrent.TimeUnit

internal class CameraLifecycleGate {
    private val lock = Any()
    private var disposed = false

    fun isActive(): Boolean = synchronized(lock) { !disposed }

    fun runIfActive(action: () -> Unit): Boolean = synchronized(lock) {
        if (disposed) {
            false
        } else {
            action()
            true
        }
    }

    fun disposeOnce(action: () -> Unit) {
        synchronized(lock) {
            if (disposed) {
                return
            }
            disposed = true
            action()
        }
    }
}

private class CameraEnrollmentController(
    private val lifecycleOwner: LifecycleOwner,
    private val onQrFound: (String) -> Unit,
) {
    private val gate = CameraLifecycleGate()
    private var cameraProvider: ProcessCameraProvider? = null
    private var imageAnalysis: ImageAnalysis? = null
    private var scanner: BarcodeScanner? = null
    private var executor: ExecutorService? = null

    fun isActive(): Boolean = gate.isActive()

    fun bind(previewView: PreviewView, provider: ProcessCameraProvider) {
        gate.runIfActive {
            try {
                cameraProvider = provider
                val preview = Preview.Builder().build().also {
                    it.setSurfaceProvider(previewView.surfaceProvider)
                }
                val options = BarcodeScannerOptions.Builder()
                    .setBarcodeFormats(Barcode.FORMAT_QR_CODE)
                    .build()
                val currentScanner = BarcodeScanning.getClient(options)
                val currentExecutor = Executors.newSingleThreadExecutor()
                scanner = currentScanner
                executor = currentExecutor
                val currentAnalysis = ImageAnalysis.Builder()
                    .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                    .build()
                    .also {
                        it.setAnalyzer(currentExecutor) { imageProxy ->
                            processImageProxy(currentScanner, imageProxy) { qrText ->
                                if (gate.isActive()) {
                                    previewView.post {
                                        if (gate.isActive()) {
                                            onQrFound(qrText)
                                        }
                                    }
                                }
                            }
                        }
                    }
                imageAnalysis = currentAnalysis
                provider.unbindAll()
                provider.bindToLifecycle(
                    lifecycleOwner,
                    CameraSelector.DEFAULT_BACK_CAMERA,
                    preview,
                    currentAnalysis,
                )
            } catch (exception: Exception) {
                Log.e("EnrollScreen", "Camera binding failed", exception)
                dispose()
            }
        }
    }

    fun dispose() {
        gate.disposeOnce {
            runCatching { imageAnalysis?.clearAnalyzer() }
            runCatching { cameraProvider?.unbindAll() }
            runCatching { scanner?.close() }
            runCatching { executor?.shutdownNow() }
            imageAnalysis = null
            cameraProvider = null
            scanner = null
            executor = null
        }
    }
}

@Composable
fun EnrollScreen(onEnrollSuccess: () -> Unit) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val coroutineScope = rememberCoroutineScope()

    var hasCameraPermission by remember {
        mutableStateOf(
            ContextCompat.checkSelfPermission(context, Manifest.permission.CAMERA) ==
                    PackageManager.PERMISSION_GRANTED
        )
    }

    var isProcessing by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }
    var manualToken by remember { mutableStateOf("") }
    var showManualEntry by remember { mutableStateOf(false) }

    var scannedToken by remember { mutableStateOf<String?>(null) }

    val permissionLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission(),
        onResult = { granted -> hasCameraPermission = granted }
    )

    fun performNetworkEnrollment() {
        val tokenRaw = scannedToken ?: return
        
        val token = try {
            val uri = Uri.parse(tokenRaw)
            uri.lastPathSegment ?: tokenRaw
        } catch (e: Exception) {
            tokenRaw
        }

        coroutineScope.launch {
            try {
                val udid = DeviceInfo.getUdid(context)
                val deviceStore = DeviceStore(context)

                var pushToken = deviceStore.pushTokenFlow.first()
                if (pushToken.isNullOrEmpty()) {
                    try {
                        pushToken = withContext(Dispatchers.IO) {
                            com.google.android.gms.tasks.Tasks.await(
                                com.google.firebase.messaging.FirebaseMessaging.getInstance().token
                            )
                        }
                        if (!pushToken.isNullOrEmpty()) {
                            deviceStore.savePushToken(pushToken)
                        }
                    } catch (e: Exception) {
                        Log.w("EnrollScreen", "FCM token not available yet; will update on next checkin", e)
                    }
                }

                val body = EnrollRequestBody(
                    token = token,
                    udid = udid,
                    platform = "android",
                    name = DeviceInfo.deviceName,
                    model = DeviceInfo.model,
                    os_version = DeviceInfo.osVersion,
                    push_token = pushToken
                )

                val response = withContext(Dispatchers.IO) {
                    ApiClient.api.enroll(body)
                }

                if (response.isSuccessful) {
                    val deviceData = response.body()?.data
                    if (deviceData != null) {
                        val deviceStore = DeviceStore(context)
                        val vpnStartError = persistIdentityThenStartVpn(
                            deviceId = deviceData.id,
                            persistIdentity = {
                                deviceStore.saveDeviceData(
                                    deviceData.id,
                                    deviceData.enrollment_generation,
                                )
                                ApiClient.updateDeviceId(deviceData.id)
                            },
                            startVpn = {
                                VidiVpnService.startMonitoring(context)
                            },
                        )
                        Toast.makeText(
                            context,
                            if (vpnStartError == null) {
                                context.getString(R.string.monitoring_starting)
                            } else {
                                Log.e("EnrollScreen", "VPN service start failed", vpnStartError)
                                context.getString(R.string.vpn_start_failed_retry)
                            },
                            if (vpnStartError == null) Toast.LENGTH_SHORT else Toast.LENGTH_LONG,
                        ).show()

                        val workRequest = PeriodicWorkRequestBuilder<HeartbeatWorker>(
                            15, TimeUnit.MINUTES, 5, TimeUnit.MINUTES
                        ).setConstraints(
                            Constraints.Builder()
                                .setRequiredNetworkType(NetworkType.CONNECTED)
                                .build(),
                        ).build()
                        WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                            HeartbeatWorker.PERIODIC_WORK_NAME,
                            ExistingPeriodicWorkPolicy.UPDATE,
                            workRequest
                        )
                        HeartbeatWorker.triggerNow(context)
                        IntegrityCoordinatorWorker.checkNow(context)

                        withContext(Dispatchers.Main) {
                            onEnrollSuccess()
                        }
                    } else {
                        errorMsg = context.getString(R.string.invalid_response_server)
                        isProcessing = false
                    }
                } else {
                    errorMsg = context.getString(R.string.enrollment_failed, response.code().toString())
                    isProcessing = false
                }
            } catch (e: Exception) {
                Log.e("EnrollScreen", "Enroll error", e)
                errorMsg = context.getString(R.string.network_error, e.localizedMessage ?: context.getString(R.string.error_unknown))
                isProcessing = false
            }
        }
    }

    val overlayPermissionLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        if (Settings.canDrawOverlays(context)) {
            performNetworkEnrollment()
        } else {
            isProcessing = false
            Toast.makeText(
                context,
                context.getString(R.string.overlay_permission_required),
                Toast.LENGTH_LONG,
            ).show()
        }
    }

    val usageAccessLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        if (UsageAccessChecker(context).state() != "allowed") {
            isProcessing = false
            Toast.makeText(
                context,
                context.getString(R.string.usage_access_required),
                Toast.LENGTH_LONG,
            ).show()
        } else if (!Settings.canDrawOverlays(context)) {
            overlayPermissionLauncher.launch(OverlayAccessPolicy.settingsIntent(context))
        } else {
            performNetworkEnrollment()
        }
    }

    fun checkAndRequestUsageAccess() {
        if (UsageAccessChecker(context).state() != "allowed") {
            usageAccessLauncher.launch(UsageAccessPolicy.settingsIntent(context))
        } else if (!Settings.canDrawOverlays(context)) {
            overlayPermissionLauncher.launch(OverlayAccessPolicy.settingsIntent(context))
        } else {
            performNetworkEnrollment()
        }
    }

    val notificationAccessLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
    ) {
        if (!NotificationAccessChecker(context).isEnabled()) {
            // Notification access is a supplemental protection capability. Do
            // not block enrollment or normal app blocking when the user skips
            // it; the status checklist keeps the repair action available.
            Toast.makeText(
                context,
                context.getString(R.string.notification_access_required),
                Toast.LENGTH_LONG,
            ).show()
        }
        checkAndRequestUsageAccess()
    }

    fun checkAndRequestNotificationAccess() {
        if (!NotificationAccessChecker(context).isEnabled()) {
            notificationAccessLauncher.launch(NotificationAccessPolicy.settingsIntent(context))
        } else {
            checkAndRequestUsageAccess()
        }
    }

    val notificationPermissionLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission()
    ) { granted ->
        if (granted &&
            ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.POST_NOTIFICATIONS,
            ) == PackageManager.PERMISSION_GRANTED
        ) {
            checkAndRequestNotificationAccess()
        } else {
            isProcessing = false
            Toast.makeText(
                context,
                context.getString(R.string.notification_permission_required),
                Toast.LENGTH_LONG,
            ).show()
        }
    }

    fun checkAndRequestNotificationPermission() {
        val permissionRequired = LockAlertReadinessPolicy.requiresNotificationPermission(
            Build.VERSION.SDK_INT,
            ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.POST_NOTIFICATIONS,
            ) == PackageManager.PERMISSION_GRANTED,
        )
        if (permissionRequired) {
            notificationPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS)
        } else {
            checkAndRequestNotificationAccess()
        }
    }

    fun isDeviceAdminActive(): Boolean {
        val dpm = context.getSystemService(android.content.Context.DEVICE_POLICY_SERVICE) as android.app.admin.DevicePolicyManager
        val componentName = android.content.ComponentName(context, com.vidi.android.worker.VidiAdminReceiver::class.java)
        return dpm.isAdminActive(componentName)
    }

    val deviceAdminLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
        onResult = {
            if (!shouldContinueAfterDeviceAdminResult(isDeviceAdminActive())) {
                Toast.makeText(context, context.getString(R.string.device_admin_declined), Toast.LENGTH_SHORT).show()
                isProcessing = false
                return@rememberLauncherForActivityResult
            }
            checkAndRequestNotificationPermission()
        }
    )

    fun checkAndRequestDeviceAdmin() {
        val componentName = android.content.ComponentName(context, com.vidi.android.worker.VidiAdminReceiver::class.java)

        if (!isDeviceAdminActive()) {
            val intent = Intent(android.app.admin.DevicePolicyManager.ACTION_ADD_DEVICE_ADMIN).apply {
                putExtra(android.app.admin.DevicePolicyManager.EXTRA_DEVICE_ADMIN, componentName)
                putExtra(android.app.admin.DevicePolicyManager.EXTRA_ADD_EXPLANATION, context.getString(R.string.device_admin_explanation))
            }
            deviceAdminLauncher.launch(intent)
        } else {
            checkAndRequestNotificationPermission()
        }
    }

    val vpnLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
        onResult = { result ->
            if (result.resultCode == android.app.Activity.RESULT_OK) {
                checkAndRequestDeviceAdmin()
            } else {
                isProcessing = false
                Toast.makeText(context, context.getString(R.string.vpn_required), Toast.LENGTH_LONG).show()
            }
        }
    )

    LaunchedEffect(Unit) {
        if (!hasCameraPermission) {
            permissionLauncher.launch(Manifest.permission.CAMERA)
        }
    }

    fun handleToken(tokenRaw: String) {
        if (isProcessing) return
        isProcessing = true
        errorMsg = null
        scannedToken = tokenRaw

        val vpnIntent = VpnService.prepare(context)
        if (vpnIntent != null) {
            vpnLauncher.launch(vpnIntent)
        } else {
            checkAndRequestDeviceAdmin()
        }
    }

    Box(modifier = Modifier.fillMaxSize()) {
        if (hasCameraPermission) {
            val currentHandleToken = rememberUpdatedState(newValue = { token: String ->
                handleToken(token)
            })
            val cameraController = remember(lifecycleOwner) {
                CameraEnrollmentController(lifecycleOwner) { token ->
                    currentHandleToken.value(token)
                }
            }
            DisposableEffect(cameraController) {
                onDispose { cameraController.dispose() }
            }

            AndroidView(
                modifier = Modifier.fillMaxSize(),
                factory = { ctx ->
                    val previewView = PreviewView(ctx)
                    val cameraProviderFuture = ProcessCameraProvider.getInstance(ctx)

                    cameraProviderFuture.addListener({
                        if (cameraController.isActive()) {
                            runCatching {
                                cameraController.bind(previewView, cameraProviderFuture.get())
                            }.onFailure { exception ->
                                Log.e("EnrollScreen", "Camera provider failed", exception)
                            }
                        }
                    }, ContextCompat.getMainExecutor(ctx))

                    previewView
                }
            )

            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color.Black.copy(alpha = 0.3f)),
                contentAlignment = Alignment.Center
            ) {
                Text(
                    stringResource(R.string.scan_qr_to_enroll),
                    color = Color.White,
                    style = MaterialTheme.typography.titleLarge,
                    modifier = Modifier.align(Alignment.TopCenter).padding(top = 64.dp)
                )
            }
        } else {
            Column(
                modifier = Modifier.fillMaxSize(),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.Center
            ) {
                Text(stringResource(R.string.camera_permission_required), textAlign = TextAlign.Center, modifier = Modifier.padding(16.dp))
                Button(onClick = { permissionLauncher.launch(Manifest.permission.CAMERA) }) {
                    Text(stringResource(R.string.grant_permission))
                }
            }
        }

        if (isProcessing) {
            Box(
                modifier = Modifier.fillMaxSize().background(Color.Black.copy(alpha = 0.7f)),
                contentAlignment = Alignment.Center
            ) {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    CircularProgressIndicator(color = Color.White)
                    Spacer(modifier = Modifier.height(16.dp))
                    Text(stringResource(R.string.enrolling), color = Color.White)
                }
            }
        }

        // ── Manual token entry panel at bottom ──────────────────────────
        Box(
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .fillMaxWidth()
                .navigationBarsPadding()
                .padding(bottom = 8.dp),
        ) {
            Surface(
                modifier = Modifier.fillMaxWidth(),
                shape = RoundedCornerShape(topStart = 16.dp, topEnd = 16.dp),
                color = MaterialTheme.colorScheme.surface.copy(alpha = 0.95f),
                tonalElevation = 8.dp,
            ) {
                Column(modifier = Modifier.padding(16.dp)) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text(
                            stringResource(R.string.manual_enrollment),
                            style = MaterialTheme.typography.titleMedium
                        )
                        IconButton(onClick = { showManualEntry = !showManualEntry }) {
                            Icon(
                                if (showManualEntry) Icons.Filled.KeyboardArrowDown
                                else Icons.Filled.KeyboardArrowUp,
                                contentDescription = stringResource(R.string.content_desc_toggle_manual)
                            )
                        }
                    }

                    if (showManualEntry) {
                        Spacer(modifier = Modifier.height(8.dp))
                        Text(
                            stringResource(R.string.enter_token_manually),
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant
                        )
                        Spacer(modifier = Modifier.height(8.dp))
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically
                        ) {
                            OutlinedTextField(
                                value = manualToken,
                                onValueChange = { manualToken = it },
                                modifier = Modifier.weight(1f),
                                label = { Text(stringResource(R.string.enrollment_token)) },
                                singleLine = true,
                                enabled = !isProcessing
                            )
                            Spacer(modifier = Modifier.width(8.dp))
                            Button(
                                onClick = { handleToken(manualToken) },
                                enabled = manualToken.isNotBlank() && !isProcessing
                            ) {
                                Text(stringResource(R.string.enroll))
                            }
                        }
                    }
                }
            }
        }

        errorMsg?.let { msg ->
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .align(Alignment.BottomCenter)
                    .padding(bottom = if (showManualEntry) 180.dp else 80.dp)
                    .padding(horizontal = 16.dp)
                    .background(Color.Red.copy(alpha = 0.85f), RoundedCornerShape(12.dp))
                    .padding(16.dp)
            ) {
                Text(msg, color = Color.White, textAlign = TextAlign.Center, modifier = Modifier.fillMaxWidth())
            }
        }
    }
}

@SuppressLint("UnsafeOptInUsageError")
private fun processImageProxy(
    scanner: com.google.mlkit.vision.barcode.BarcodeScanner,
    imageProxy: ImageProxy,
    onQrFound: (String) -> Unit
) {
    val mediaImage = imageProxy.image
    if (mediaImage != null) {
        val image = InputImage.fromMediaImage(mediaImage, imageProxy.imageInfo.rotationDegrees)
        scanner.process(image)
            .addOnSuccessListener { barcodes ->
                for (barcode in barcodes) {
                    val rawValue = barcode.rawValue
                    if (rawValue != null) {
                        onQrFound(rawValue)
                        break
                    }
                }
            }
            .addOnFailureListener { Log.e("EnrollScreen", "Barcode scanning failed", it) }
            .addOnCompleteListener { imageProxy.close() }
    } else {
        imageProxy.close()
    }
}
