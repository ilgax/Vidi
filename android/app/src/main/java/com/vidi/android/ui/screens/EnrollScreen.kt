package com.vidi.android.ui.screens

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.content.Intent
import android.content.pm.PackageManager
import android.net.Uri
import android.net.VpnService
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
import androidx.compose.material3.Button
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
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
import androidx.work.ExistingPeriodicWorkPolicy
import androidx.work.PeriodicWorkRequestBuilder
import androidx.work.WorkManager
import com.vidi.android.worker.VidiVpnService
import com.google.mlkit.vision.barcode.BarcodeScannerOptions
import com.google.mlkit.vision.barcode.BarcodeScanning
import com.google.mlkit.vision.barcode.common.Barcode
import com.google.mlkit.vision.common.InputImage
import com.vidi.android.R
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.EnrollRequestBody
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.util.DeviceInfo
import com.vidi.android.worker.HeartbeatWorker
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.util.concurrent.Executors
import java.util.concurrent.TimeUnit

@Composable
fun EnrollScreen(onEnrollSuccess: () -> Unit) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val coroutineScope = rememberCoroutineScope()
    
    var hasCameraPermission by remember {
        mutableStateOf(
            ContextCompat.checkSelfPermission(
                context,
                Manifest.permission.CAMERA
            ) == PackageManager.PERMISSION_GRANTED
        )
    }

    var isProcessing by remember { mutableStateOf(false) }
    var errorMsg by remember { mutableStateOf<String?>(null) }

    val permissionLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.RequestPermission(),
        onResult = { granted ->
            hasCameraPermission = granted
        }
    )

    val vpnLauncher = rememberLauncherForActivityResult(
        contract = ActivityResultContracts.StartActivityForResult(),
        onResult = { result ->
            if (result.resultCode == android.app.Activity.RESULT_OK) {
                val intent = Intent(context, VidiVpnService::class.java)
                context.startService(intent)
                Toast.makeText(context, context.getString(R.string.monitoring_started), Toast.LENGTH_SHORT).show()
            }
            onEnrollSuccess()
        }
    )

    LaunchedEffect(Unit) {
        if (!hasCameraPermission) {
            permissionLauncher.launch(Manifest.permission.CAMERA)
        }
    }

    fun handleQrCode(qrText: String) {
        if (isProcessing) return
        isProcessing = true
        errorMsg = null

        // Extract token. It might be a full URL (dashboard format) or raw token.
        val token = try {
            val uri = Uri.parse(qrText)
            uri.lastPathSegment ?: qrText
        } catch (e: Exception) {
            qrText
        }

        coroutineScope.launch {
            try {
                // 1. Call enroll API
                val udid = DeviceInfo.getUdid(context)
                val body = EnrollRequestBody(
                    token = token,
                    udid = udid,
                    platform = "android",
                    name = DeviceInfo.deviceName,
                    model = DeviceInfo.model,
                    os_version = DeviceInfo.osVersion,
                    push_token = null
                )

                val response = withContext(Dispatchers.IO) {
                    ApiClient.api.enroll(body)
                }

                if (response.isSuccessful) {
                    val deviceData = response.body()?.data
                    if (deviceData != null) {
                        // 2. Save to DataStore
                        val deviceStore = DeviceStore(context)
                        deviceStore.saveDeviceData(deviceData.id, deviceData.status)

                        // 3. Schedule HeartbeatWorker
                        val workRequest = PeriodicWorkRequestBuilder<HeartbeatWorker>(
                            15, TimeUnit.MINUTES,
                            5, TimeUnit.MINUTES
                        ).build()
                        WorkManager.getInstance(context).enqueueUniquePeriodicWork(
                            "heartbeat_worker",
                            ExistingPeriodicWorkPolicy.UPDATE,
                            workRequest
                        )

                        // 4. Start VPN monitoring
                        withContext(Dispatchers.Main) {
                            val vpnIntent = VpnService.prepare(context)
                            if (vpnIntent != null) {
                                vpnLauncher.launch(vpnIntent)
                            } else {
                                val intent = Intent(context, VidiVpnService::class.java)
                                context.startService(intent)
                                Toast.makeText(context, context.getString(R.string.monitoring_started), Toast.LENGTH_SHORT).show()
                                onEnrollSuccess()
                            }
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
                errorMsg = context.getString(R.string.network_error, e.localizedMessage ?: "Unknown")
                isProcessing = false
            }
        }
    }

    Box(modifier = Modifier.fillMaxSize()) {
        if (hasCameraPermission) {
            AndroidView(
                modifier = Modifier.fillMaxSize(),
                factory = { ctx ->
                    val previewView = PreviewView(ctx)
                    val cameraProviderFuture = ProcessCameraProvider.getInstance(ctx)

                    cameraProviderFuture.addListener({
                        val cameraProvider = cameraProviderFuture.get()
                        
                        val preview = Preview.Builder().build().also {
                            it.setSurfaceProvider(previewView.surfaceProvider)
                        }

                        val options = BarcodeScannerOptions.Builder()
                            .setBarcodeFormats(Barcode.FORMAT_QR_CODE)
                            .build()
                        val scanner = BarcodeScanning.getClient(options)
                        val executor = Executors.newSingleThreadExecutor()

                        val imageAnalysis = ImageAnalysis.Builder()
                            .setBackpressureStrategy(ImageAnalysis.STRATEGY_KEEP_ONLY_LATEST)
                            .build()
                            .also {
                                it.setAnalyzer(executor) { imageProxy ->
                                    processImageProxy(scanner, imageProxy) { qrText ->
                                        // Run on main thread
                                        previewView.post {
                                            handleQrCode(qrText)
                                        }
                                    }
                                }
                            }

                        try {
                            cameraProvider.unbindAll()
                            cameraProvider.bindToLifecycle(
                                lifecycleOwner,
                                CameraSelector.DEFAULT_BACK_CAMERA,
                                preview,
                                imageAnalysis
                            )
                        } catch (e: Exception) {
                            Log.e("EnrollScreen", "Camera binding failed", e)
                        }
                    }, ContextCompat.getMainExecutor(ctx))

                    previewView
                }
            )
            
            // Scanner overlay
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color.Black.copy(alpha = 0.5f)),
                contentAlignment = Alignment.Center
            ) {
                Box(
                    modifier = Modifier
                        .size(250.dp)
                        .background(Color.Transparent)
                ) {
                    // A simple square cutout effect would require a custom canvas,
                    // but for v1, just a clear center or simple box border is fine.
                    // We can just rely on the user pointing the camera.
                }
                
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
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color.Black.copy(alpha = 0.7f)),
                contentAlignment = Alignment.Center
            ) {
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    CircularProgressIndicator(color = Color.White)
                    Spacer(modifier = Modifier.height(16.dp))
                    Text(stringResource(R.string.enrolling), color = Color.White)
                }
            }
        }

        errorMsg?.let { msg ->
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .align(Alignment.BottomCenter)
                    .padding(16.dp)
                    .background(Color.Red.copy(alpha = 0.8f))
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
            .addOnFailureListener {
                Log.e("EnrollScreen", "Barcode scanning failed", it)
            }
            .addOnCompleteListener {
                imageProxy.close()
            }
    } else {
        imageProxy.close()
    }
}
