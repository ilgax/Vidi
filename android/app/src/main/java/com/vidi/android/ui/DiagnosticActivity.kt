package com.vidi.android.ui

import android.content.Intent
import android.content.pm.ApplicationInfo
import android.content.pm.PackageManager
import android.os.Bundle
import android.util.Log
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import com.vidi.android.BuildConfig
import com.vidi.android.R
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.DevModeRequest
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.worker.ProtectionHealthCollector
import com.vidi.android.worker.VidiVpnService
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import kotlin.math.PI
import kotlin.math.cos
import kotlin.math.min
import kotlin.math.sin

// ── Colour palette ────────────────────────────────────────────────────────────
private val BgDark      = Color(0xFF0A0E1A)
private val BgCard      = Color(0xFF111827)
private val AccentBlue  = Color(0xFF3B82F6)
private val AccentGreen = Color(0xFF10B981)
private val AccentRed   = Color(0xFFEF4444)
private val TextPrim    = Color(0xFFE5E7EB)
private val TextMuted   = Color(0xFF6B7280)
private val TermGreen   = Color(0xFF00FF00)

private object DiagnosticText {
    const val passwordPrompt = "> whatever you do at the crossroads. "
    const val unauthorized = "[SYSTEM] Unauthorized access detected..."
    const val passphraseRequired = "[VIDI]   Developer passphrase required:"
    const val accessDenied = "[SYSTEM] ACCESS DENIED. Press Back to exit."
    const val secondFactorRequired = "[VIDI]   Second factor required:"
    const val patternPrompt = "[VIDI]   Draw ring pattern (top = 0, clockwise)"
    const val portalLabel = "// DEV PORTAL"
    const val consoleTitle = "Vidi Developer Console"
    const val devModeTitle = "Dev Mode"
    const val devModeSubtitle = "Bypass Vidi VPN and suppress scoring alerts"
    const val bypassBlockingTitle = "Bypass blocking"
    const val bypassBlockingSubtitle =
        "Temporarily disables app and notification blocking on this device."
    const val stealthModeTitle = "Stealth Mode"
    const val stealthModeSubtitle = "Exclude selected apps from DNS monitoring and screen-time"
    const val hiddenAppsLabel = "Hidden apps"
    const val deviceInfoTitle = "Device Info"
    const val deviceIDLabel = "Device ID"
    const val apiBaseLabel = "API Base"
    const val backendScoringLabel = "Backend scoring"
}

private fun ringPointOffsets(size: Size): List<Offset> {
    val radius = min(size.width, size.height) * 0.36f
    if (radius <= 0f) return emptyList()

    val center = Offset(size.width / 2f, size.height / 2f)
    return List(DevPortalPatternPolicy.POINT_COUNT) { index ->
        val angle = -PI / 2 + (2 * PI * index / DevPortalPatternPolicy.POINT_COUNT)
        Offset(
            x = center.x + cos(angle).toFloat() * radius,
            y = center.y + sin(angle).toFloat() * radius,
        )
    }
}

private fun segmentProgressAtPoint(
    start: Offset,
    end: Offset,
    point: Offset,
    radius: Float,
): Float? {
    val deltaX = end.x - start.x
    val deltaY = end.y - start.y
    val lengthSquared = deltaX * deltaX + deltaY * deltaY
    val progress = if (lengthSquared == 0f) {
        0f
    } else {
        (
            ((point.x - start.x) * deltaX + (point.y - start.y) * deltaY) /
                lengthSquared
            ).coerceIn(0f, 1f)
    }
    val closestX = start.x + progress * deltaX
    val closestY = start.y + progress * deltaY
    val distanceX = point.x - closestX
    val distanceY = point.y - closestY
    return progress.takeIf { distanceX * distanceX + distanceY * distanceY <= radius * radius }
}

private fun pointsCrossed(
    start: Offset,
    end: Offset,
    points: List<Offset>,
    radius: Float,
): List<Int> = points.mapIndexedNotNull { index, point ->
    segmentProgressAtPoint(start, end, point, radius)?.let { index to it }
}.sortedBy { it.second }.map { it.first }

class DiagnosticActivity : ComponentActivity() {

    companion object {
        private const val TAG = "DiagnosticActivity"
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        WindowCompat.setDecorFitsSystemWindows(window, false)
        val controller = WindowInsetsControllerCompat(window, window.decorView)
        controller.hide(WindowInsetsCompat.Type.systemBars())
        controller.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)

        setContent {
            MaterialTheme {
                var gameState by remember { mutableStateOf("password") }
                var devPortalChallenge by remember { mutableStateOf<String?>(null) }
                var devPortalProof by remember { mutableStateOf<String?>(null) }

                when (gameState) {
                    "password" -> PasswordScreen(
                        onSuccess = { challenge ->
                            devPortalChallenge = challenge
                            gameState = "pattern"
                        },
                        onFailure = { gameState = "denied" },
                    )
                    "pattern"  -> PatternScreen(
                        challenge = devPortalChallenge.orEmpty(),
                        onSuccess = { proof ->
                            devPortalProof = proof
                            gameState = "portal"
                        },
                        onFailure = { gameState = "denied" }
                    )
                    "portal"   -> DevPortal(
                        proof = devPortalProof,
                        onProofConsumed = { devPortalProof = null },
                        onAuthorizationRequired = {
                            devPortalChallenge = null
                            devPortalProof = null
                            gameState = "password"
                        },
                    )
                    "denied"   -> DeniedScreen()
                }
            }
        }

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() { finish() }
        })
    }

    // ── Password screen ────────────────────────────────────────────────────────

    @Composable
    fun PasswordScreen(onSuccess: (String) -> Unit, onFailure: () -> Unit) {
        var input by remember { mutableStateOf("") }
        val focusRequester = remember { FocusRequester() }
        var isVerifying by remember { mutableStateOf(false) }
        var attempts by remember { mutableStateOf(0) }
        var errorMessage by remember { mutableStateOf("") }
        val fullPrompt = DiagnosticText.passwordPrompt
        var animatedPrompt by remember { mutableStateOf("") }
        var isPromptReady by remember { mutableStateOf(false) }
        val scope = rememberCoroutineScope()

        LaunchedEffect(Unit) {
            for (char in fullPrompt) {
                animatedPrompt += char
                delay(30)
            }
            isPromptReady = true
        }

        // The text field is conditionally composed above. Request focus from a
        // separate effect so the FocusRequester is attached before use.
        LaunchedEffect(isPromptReady) {
            if (isPromptReady) {
                focusRequester.requestFocus()
            }
        }

        fun submitPassphrase() {
            val candidate = input
            if (isVerifying || candidate.isBlank()) return

            isVerifying = true
            errorMessage = ""
            scope.launch {
                val challenge = verifyDevPortalPassphrase(candidate)
                isVerifying = false
                if (challenge != null) {
                    onSuccess(challenge)
                } else {
                    attempts++
                    input = ""
                    if (attempts >= 3) {
                        onFailure()
                    } else {
                        errorMessage = "[WARN]   ${3 - attempts} attempt(s) remaining"
                    }
                }
            }
        }

        BlackTerminal {
            Column {
                Text(DiagnosticText.unauthorized, color = TermGreen.copy(alpha = 0.4f), fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                Spacer(Modifier.height(12.dp))
                Text(DiagnosticText.passphraseRequired, color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                Spacer(Modifier.height(8.dp))
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text(animatedPrompt, color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                    if (isPromptReady) {
                        BasicTextField(
                            value = input,
                            onValueChange = { input = it },
                            modifier = Modifier.fillMaxWidth().focusRequester(focusRequester),
                            textStyle = TextStyle(color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp),
                            cursorBrush = SolidColor(TermGreen),
                            visualTransformation = VisualTransformation.None,
                            keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                            keyboardActions = KeyboardActions(onDone = { submitPassphrase() })
                        )
                    }
                }
                if (isVerifying) {
                    Text(
                        "[AUTH]   Verifying passphrase...",
                        color = TextMuted,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 12.sp,
                    )
                }
                if (errorMessage.isNotEmpty()) {
                    Text(
                        errorMessage,
                        color = AccentRed,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 12.sp,
                    )
                }
            }
        }
    }

    // ── Denied screen ──────────────────────────────────────────────────────────

    @Composable
    fun DeniedScreen() {
        BlackTerminal {
            Text(DiagnosticText.accessDenied, color = AccentRed, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
        }
    }

    // ── Ring pattern screen ────────────────────────────────────────────────────

    @Composable
    fun PatternScreen(challenge: String, onSuccess: (String) -> Unit, onFailure: () -> Unit) {
        var pattern by remember { mutableStateOf(emptyList<Int>()) }
        var attempts by remember { mutableStateOf(0) }
        var shake by remember { mutableStateOf(false) }
        var isVerifying by remember { mutableStateOf(false) }
        var inputMessage by remember { mutableStateOf("") }
        var dragPosition by remember { mutableStateOf<Offset?>(null) }
        var ringSize by remember { mutableStateOf(Size.Zero) }
        val scope = rememberCoroutineScope()
        val ringPoints = remember(ringSize) { ringPointOffsets(ringSize) }
        val hitRadius = with(androidx.compose.ui.platform.LocalDensity.current) { 34.dp.toPx() }

        LaunchedEffect(shake) {
            if (shake) { delay(500); shake = false }
        }

        fun recordFailedAttempt() {
            attempts++
            shake = true
            if (attempts >= 3) {
                onFailure()
            } else {
                inputMessage = "[WARN]   ${3 - attempts} attempt(s) remaining"
            }
        }

        fun submitPattern() {
            val submittedPattern = pattern
            pattern = emptyList()
            dragPosition = null

            if (isVerifying) return
            if (!DevPortalPatternPolicy.isValid(submittedPattern)) {
                inputMessage = "[WARN]   Pattern needs at least ${DevPortalPatternPolicy.MIN_POINTS} points"
                shake = true
                return
            }

            inputMessage = ""
            isVerifying = true
            scope.launch {
                val result = verifyDevPortal(
                    challenge,
                    DevPortalPatternPolicy.serialize(submittedPattern),
                )
                isVerifying = false
                if (result != null) {
                    onSuccess(result)
                } else {
                    recordFailedAttempt()
                }
            }
        }

        BlackTerminal {
            Column(
                modifier = Modifier.fillMaxSize(),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.Center,
            ) {
                Text(
                    DiagnosticText.secondFactorRequired,
                    color = TermGreen,
                    fontFamily = FontFamily.Monospace,
                    fontSize = 13.sp,
                )
                Spacer(Modifier.height(8.dp))
                Text(
                    DiagnosticText.patternPrompt,
                    color = TermGreen.copy(alpha = 0.6f),
                    fontFamily = FontFamily.Monospace,
                    fontSize = 12.sp,
                )
                Spacer(Modifier.height(16.dp))

                Box(
                    modifier = Modifier
                        .fillMaxWidth()
                        .aspectRatio(1f)
                        .onSizeChanged { size ->
                            ringSize = Size(size.width.toFloat(), size.height.toFloat())
                        }
                        .pointerInput(isVerifying, ringSize) {
                            var lastPointer: Offset? = null

                            detectDragGestures(
                                onDragStart = { position ->
                                    if (!isVerifying) {
                                        pattern = emptyList()
                                        inputMessage = ""
                                        lastPointer = position
                                        pointsCrossed(
                                            position,
                                            position,
                                            ringPoints,
                                            hitRadius,
                                        ).forEach { point ->
                                            pattern = DevPortalPatternPolicy.appendPoint(pattern, point)
                                        }
                                        dragPosition = position
                                    }
                                },
                                onDrag = { change, _ ->
                                    if (!isVerifying) {
                                        val previous = lastPointer ?: change.position
                                        pointsCrossed(
                                            previous,
                                            change.position,
                                            ringPoints,
                                            hitRadius,
                                        ).forEach { point ->
                                            pattern = DevPortalPatternPolicy.appendPoint(pattern, point)
                                        }
                                        lastPointer = change.position
                                        dragPosition = change.position
                                    }
                                },
                                onDragEnd = {
                                    lastPointer = null
                                    if (!isVerifying) submitPattern()
                                },
                                onDragCancel = {
                                    lastPointer = null
                                    dragPosition = null
                                },
                            )
                        },
                ) {
                    Canvas(Modifier.fillMaxSize()) {
                        val center = Offset(size.width / 2f, size.height / 2f)
                        val ringRadius = min(size.width, size.height) * 0.36f
                        val lineColor = if (shake) AccentRed else TermGreen

                        drawCircle(
                            color = TermGreen.copy(alpha = 0.08f),
                            center = center,
                            radius = ringRadius,
                            style = Stroke(width = 1.dp.toPx()),
                        )

                        pattern.zipWithNext().forEach { (from, to) ->
                            val start = ringPoints.getOrNull(from)
                            val end = ringPoints.getOrNull(to)
                            if (start != null && end != null) {
                                drawLine(
                                    color = lineColor,
                                    start = start,
                                    end = end,
                                    strokeWidth = 5.dp.toPx(),
                                )
                            }
                        }

                        val currentIndex = pattern.lastOrNull()
                        val current = currentIndex?.let { ringPoints.getOrNull(it) }
                        if (current != null && dragPosition != null) {
                            drawLine(
                                color = lineColor.copy(alpha = 0.6f),
                                start = current,
                                end = dragPosition!!,
                                strokeWidth = 3.dp.toPx(),
                            )
                        }

                        ringPoints.forEachIndexed { index, point ->
                            val selected = index in pattern
                            drawCircle(
                                color = if (selected) lineColor else TermGreen.copy(alpha = 0.18f),
                                center = point,
                                radius = if (selected) 15.dp.toPx() else 11.dp.toPx(),
                            )
                            drawCircle(
                                color = lineColor.copy(alpha = if (selected) 0.9f else 0.5f),
                                center = point,
                                radius = 20.dp.toPx(),
                                style = Stroke(width = 1.dp.toPx()),
                            )
                        }
                    }
                }

                Spacer(Modifier.height(12.dp))
                Text(
                    if (isVerifying) {
                        "[AUTH]   Verifying pattern..."
                    } else {
                        "[PATH]   ${pattern.size} point(s)"
                    },
                    color = if (shake) AccentRed else TextMuted,
                    fontFamily = FontFamily.Monospace,
                    fontSize = 12.sp,
                )
                if (inputMessage.isNotEmpty()) {
                    Text(
                        inputMessage,
                        color = AccentRed,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 12.sp,
                    )
                }
                if (attempts > 0) {
                    Text(
                        "[WARN]   ${3 - attempts} attempt(s) remaining",
                        color = AccentRed,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 12.sp,
                    )
                }
                TextButton(
                    onClick = {
                        if (!isVerifying) {
                            pattern = emptyList()
                            dragPosition = null
                            inputMessage = ""
                        }
                    },
                ) {
                    Text("CLEAR", color = TermGreen, fontFamily = FontFamily.Monospace)
                }
            }
        }
    }

    // ── Dev Portal ─────────────────────────────────────────────────────────────

    @Composable
    fun DevPortal(
        proof: String?,
        onProofConsumed: () -> Unit,
        onAuthorizationRequired: () -> Unit,
    ) {
        val scope = rememberCoroutineScope()
        val deviceStore = remember { DeviceStore(this@DiagnosticActivity) }
        // Read persisted state
        var devMode by remember { mutableStateOf(false) }
        var bypassBlocking by remember { mutableStateOf(false) }
        var stealthMode by remember { mutableStateOf(false) }
        var hiddenPackages by remember { mutableStateOf<Set<String>>(emptySet()) }
        var initialized by remember { mutableStateOf(false) }

        // Sync from DataStore on first load
        LaunchedEffect(Unit) {
            devMode = deviceStore.devModeFlow.first()
            bypassBlocking = deviceStore.bypassBlockingFlow.first()
            stealthMode = deviceStore.stealthModeFlow.first()
            hiddenPackages = deviceStore.hiddenScreenTimePackagesFlow.first()
            initialized = true
        }

        var statusMessage by remember { mutableStateOf("") }
        var isLoading by remember { mutableStateOf(false) }

        fun restartVpn() {
            val intent = Intent(this@DiagnosticActivity, VidiVpnService::class.java)
                .apply { action = "RESTART" }
            startForegroundService(intent)
        }

        if (!initialized) {
            Box(Modifier.fillMaxSize().background(BgDark), contentAlignment = Alignment.Center) {
                CircularProgressIndicator(color = AccentBlue)
            }
            return
        }

        Box(
            modifier = Modifier
                .fillMaxSize()
                .background(Brush.verticalGradient(listOf(BgDark, Color(0xFF0D1526))))
        ) {
            Column(
                modifier = Modifier
                    .fillMaxSize()
                    .verticalScroll(rememberScrollState())
                    .padding(24.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp)
            ) {
                // Header
                Spacer(Modifier.height(8.dp))
                Text(
                    DiagnosticText.portalLabel,
                    color = AccentBlue,
                    fontSize = 11.sp,
                    fontFamily = FontFamily.Monospace,
                    letterSpacing = 3.sp
                )
                Text(
                    DiagnosticText.consoleTitle,
                    color = TextPrim,
                    fontSize = 22.sp,
                    fontWeight = FontWeight.Bold
                )
                Text(
                    "v${BuildConfig.VERSION_NAME} | ${BuildConfig.BUILD_TYPE}",
                    color = TextMuted,
                    fontSize = 12.sp,
                    fontFamily = FontFamily.Monospace
                )

                HorizontalDivider(color = Color(0xFF1F2937), thickness = 1.dp)

                // Dev Mode card
                DevCard(
                    title = DiagnosticText.devModeTitle,
                    subtitle = DiagnosticText.devModeSubtitle,
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                if (devMode) "ACTIVE - scoring suppressed" else "INACTIVE",
                                color = if (devMode) AccentGreen else TextMuted,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace
                            )
                        }
                        Switch(
                            checked = devMode,
                            onCheckedChange = { newValue ->
                                if (!isLoading) {
                                    val proofForRequest = DevModeAuthorizationPolicy.proofForChange(newValue, proof)
                                    if (newValue && proofForRequest == null) {
                                        onAuthorizationRequired()
                                        return@Switch
                                    }
                                    scope.launch {
                                        isLoading = true
                                        statusMessage = ""
                                        try {
                                            // Tell the backend
                                            val resp = ApiClient.api.setDevMode(
                                                DevModeRequest(dev_mode = newValue, proof = proofForRequest)
                                            )
                                            if (resp.isSuccessful || resp.code() == 200) {
                                                devMode = newValue
                                                deviceStore.saveDevMode(newValue)
                                                ProtectionHealthCollector.devModeOverride = newValue
                                                
                                                // Adjust VPN based on new state
                                                if (newValue) {
                                                    val stopIntent = Intent(this@DiagnosticActivity, VidiVpnService::class.java)
                                                        .apply { action = "STOP" }
                                                    startService(stopIntent)
                                                    statusMessage = "OK Dev mode enabled. Vidi VPN stopped."
                                                } else {
                                                    val startIntent = Intent(this@DiagnosticActivity, VidiVpnService::class.java)
                                                    startForegroundService(startIntent)
                                                    statusMessage = "OK Dev mode disabled."
                                                }
                                            } else {
                                                statusMessage = "ERROR Backend error ${resp.code()}"
                                            }
                                        } catch (e: Exception) {
                                            statusMessage = "ERROR Network error: ${e.message ?: "unknown"}"
                                        } finally {
                                            if (newValue) onProofConsumed()
                                            isLoading = false
                                        }
                                    }
                                }
                            },
                            colors = SwitchDefaults.colors(
                                checkedThumbColor = AccentGreen,
                                checkedTrackColor = AccentGreen.copy(alpha = 0.3f),
                                uncheckedThumbColor = TextMuted,
                                uncheckedTrackColor = TextMuted.copy(alpha = 0.2f)
                            )
                        )
                    }
                    AnimatedVisibility(visible = isLoading) {
                        LinearProgressIndicator(
                            modifier = Modifier.fillMaxWidth().padding(top = 8.dp),
                            color = AccentBlue,
                            trackColor = Color(0xFF1F2937)
                        )
                    }
                    AnimatedVisibility(visible = statusMessage.isNotEmpty(), enter = fadeIn(), exit = fadeOut()) {
                        Text(
                            statusMessage,
                            color = if (statusMessage.startsWith("OK")) AccentGreen else AccentRed,
                            fontSize = 12.sp,
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.padding(top = 8.dp)
                        )
                    }
                }

                // Local developer-only enforcement override
                DevCard(
                    title = DiagnosticText.bypassBlockingTitle,
                    subtitle = DiagnosticText.bypassBlockingSubtitle,
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                if (bypassBlocking) {
                                    "ACTIVE - enforcement bypassed"
                                } else {
                                    "INACTIVE - blocking enforced"
                                },
                                color = if (bypassBlocking) AccentGreen else TextMuted,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace
                            )
                        }
                        Switch(
                            checked = bypassBlocking,
                            onCheckedChange = { newValue ->
                                if (!isLoading) {
                                    scope.launch {
                                        isLoading = true
                                        statusMessage = ""
                                        try {
                                            deviceStore.saveBypassBlocking(newValue)
                                            bypassBlocking = newValue
                                            statusMessage = if (newValue) {
                                                "OK App and notification blocking bypassed"
                                            } else {
                                                "OK App and notification blocking restored"
                                            }
                                        } catch (e: Exception) {
                                            statusMessage =
                                                "ERROR Could not save bypass: ${e.message ?: "unknown"}"
                                        } finally {
                                            isLoading = false
                                        }
                                    }
                                }
                            },
                            colors = SwitchDefaults.colors(
                                checkedThumbColor = AccentGreen,
                                checkedTrackColor = AccentGreen.copy(alpha = 0.3f),
                                uncheckedThumbColor = TextMuted,
                                uncheckedTrackColor = TextMuted.copy(alpha = 0.2f)
                            )
                        )
                    }
                }

                // Stealth Mode card
                DevCard(
                    title = DiagnosticText.stealthModeTitle,
                    subtitle = DiagnosticText.stealthModeSubtitle,
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                if (stealthMode) "ACTIVE - ${hiddenPackages.size} app(s) hidden"
                                else "INACTIVE",
                                color = if (stealthMode) AccentGreen else TextMuted,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace
                            )
                        }
                        Switch(
                            checked = stealthMode,
                            onCheckedChange = { newValue ->
                                scope.launch {
                                    deviceStore.saveStealthMode(newValue)
                                    stealthMode = newValue
                                    restartVpn()
                                    statusMessage = if (newValue) {
                                        "OK Stealth mode enabled"
                                    } else {
                                        "OK Stealth mode disabled"
                                    }
                                }
                            },
                            colors = SwitchDefaults.colors(
                                checkedThumbColor = AccentGreen,
                                checkedTrackColor = AccentGreen.copy(alpha = 0.3f),
                                uncheckedThumbColor = TextMuted,
                                uncheckedTrackColor = TextMuted.copy(alpha = 0.2f)
                            )
                        )
                    }
                    Spacer(Modifier.height(12.dp))
                    Text(
                        DiagnosticText.hiddenAppsLabel,
                        color = TextMuted,
                        fontSize = 12.sp,
                        fontFamily = FontFamily.Monospace
                    )
                    HiddenAppsList(
                        hiddenPackages = hiddenPackages,
                        onToggle = { pkg, checked ->
                            val updated = if (checked) {
                                hiddenPackages + pkg
                            } else {
                                hiddenPackages - pkg
                            }
                            hiddenPackages = updated
                            scope.launch {
                                deviceStore.saveHiddenScreenTimePackages(updated)
                                if (stealthMode) restartVpn()
                            }
                        },
                    )
                }

                // Info card
                DevCard(title = DiagnosticText.deviceInfoTitle, subtitle = null) {
                    val deviceStore2 = remember { DeviceStore(this@DiagnosticActivity) }
                    val unassigned = "-"
                    val deviceId by deviceStore2.deviceIdFlow.collectAsState(initial = unassigned)
                    InfoRow(
                        DiagnosticText.deviceIDLabel,
                        DeviceIdDisplayPolicy.compact(deviceId ?: unassigned),
                    )
                    InfoRow(DiagnosticText.apiBaseLabel, BuildConfig.API_BASE_URL)
                    InfoRow(
                        DiagnosticText.backendScoringLabel,
                        if (devMode) "SUPPRESSED" else "ACTIVE",
                    )
                }
            }
        }
    }

    // ── Shared composables ─────────────────────────────────────────────────────

    @Composable
    fun DevCard(title: String, subtitle: String?, content: @Composable ColumnScope.() -> Unit) {
        Card(
            modifier = Modifier.fillMaxWidth(),
            shape = RoundedCornerShape(12.dp),
            colors = CardDefaults.cardColors(containerColor = BgCard)
        ) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(title, color = TextPrim, fontSize = 15.sp, fontWeight = FontWeight.SemiBold)
                if (subtitle != null) {
                    Text(subtitle, color = TextMuted, fontSize = 12.sp)
                }
                Spacer(Modifier.height(8.dp))
                content()
            }
        }
    }

    @Composable
    fun InfoRow(label: String, value: String) {
        Row(
            modifier = Modifier.fillMaxWidth().padding(vertical = 2.dp),
            horizontalArrangement = Arrangement.SpaceBetween
        ) {
            Text(label, color = TextMuted, fontSize = 12.sp, fontFamily = FontFamily.Monospace)
            Text(value, color = TextPrim, fontSize = 12.sp, fontFamily = FontFamily.Monospace)
        }
    }

    @Composable
    fun HiddenAppsList(
        hiddenPackages: Set<String>,
        onToggle: (packageName: String, checked: Boolean) -> Unit,
    ) {
        var searchQuery by remember { mutableStateOf("") }
        val allApps = remember {
            packageManager.getInstalledApplications(0)
                .filter { it.packageName.isNotBlank() && it.packageName != packageName }
                .map { app ->
                    StealthAppOption(
                        packageName = app.packageName,
                        displayName = appLabelFor(app.packageName),
                    )
                }
                .sortedBy { it.displayName.lowercase() }
        }
        val apps = remember(allApps, searchQuery) {
            StealthAppPickerPolicy.filter(allApps, searchQuery)
        }

        BasicTextField(
            value = searchQuery,
            onValueChange = { searchQuery = it },
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 48.dp)
                .background(Color(0xFF0D1526), RoundedCornerShape(6.dp))
                .border(1.dp, TextMuted, RoundedCornerShape(6.dp))
                .padding(horizontal = 12.dp, vertical = 12.dp),
            singleLine = true,
            textStyle = TextStyle(
                color = TextPrim,
                fontSize = 13.sp,
                fontFamily = FontFamily.Monospace,
            ),
            cursorBrush = SolidColor(AccentBlue),
            decorationBox = { innerTextField ->
                Box {
                    if (searchQuery.isEmpty()) {
                        Text(
                            "Search by app name or package",
                            color = TextMuted,
                            fontSize = 13.sp,
                            fontFamily = FontFamily.Monospace,
                        )
                    }
                    innerTextField()
                }
            },
        )

        if (apps.isEmpty()) {
            Text(
                if (searchQuery.isBlank()) {
                    "No installed apps found."
                } else {
                    "No installed apps match this search."
                },
                color = TextMuted,
                fontSize = 12.sp,
                fontFamily = FontFamily.Monospace,
                modifier = Modifier.padding(vertical = 16.dp),
            )
        } else {
            LazyColumn(modifier = Modifier.fillMaxWidth().height(280.dp)) {
                items(apps, key = { it.packageName }) { app ->
                    val hidden = app.packageName in hiddenPackages
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(vertical = 6.dp),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                app.displayName,
                                color = TextPrim,
                                fontSize = 13.sp,
                                maxLines = 1
                            )
                            Text(
                                app.packageName,
                                color = TextMuted,
                                fontSize = 10.sp,
                                fontFamily = FontFamily.Monospace,
                                maxLines = 1
                            )
                        }
                        Checkbox(
                            checked = hidden,
                            onCheckedChange = { checked -> onToggle(app.packageName, checked) },
                            colors = CheckboxDefaults.colors(
                                checkedColor = AccentGreen,
                                uncheckedColor = TextMuted
                            )
                        )
                    }
                }
            }
        }
    }

    private fun appLabelFor(packageName: String): String = try {
        val info = if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.TIRAMISU) {
            packageManager.getApplicationInfo(
                packageName,
                PackageManager.ApplicationInfoFlags.of(0L)
            )
        } else {
            @Suppress("DEPRECATION")
            packageManager.getApplicationInfo(packageName, 0)
        }
        packageManager.getApplicationLabel(info)?.toString() ?: packageName
    } catch (_: Exception) {
        packageName
    }

    @Composable
    fun BlackTerminal(content: @Composable () -> Unit) {
        Surface(modifier = Modifier.fillMaxSize(), color = Color.Black) {
            Box(modifier = Modifier.fillMaxSize().padding(32.dp)) { content() }
        }
    }

    private suspend fun verifyDevPortalPassphrase(passphrase: String): String? {
        return try {
            val response = withContext(Dispatchers.IO) {
                ApiClient.api.verifyDevPortalPassphrase(
                    com.vidi.android.data.api.DevPortalPassphraseRequest(passphrase)
                )
            }
            response.body()?.data
                ?.takeIf { response.isSuccessful && it.authorized && it.challenge.isNotBlank() }
                ?.challenge
        } catch (e: Exception) {
            Log.e(TAG, "Dev portal passphrase verification failed", e)
            null
        }
    }

    private suspend fun verifyDevPortal(challenge: String, pattern: String): String? {
        return try {
            val response = withContext(Dispatchers.IO) {
                ApiClient.api.devPortalAuth(
                    com.vidi.android.data.api.DevPortalAuthRequest(challenge, pattern)
                )
            }
            response.body()?.data
                ?.takeIf { response.isSuccessful && it.authorized && it.proof.isNotBlank() }
                ?.proof
        } catch (e: Exception) {
            Log.e(TAG, "Dev portal auth failed", e)
            null
        }
    }

}
