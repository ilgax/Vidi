package com.vidi.android.ui

import android.content.pm.PackageManager
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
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
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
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
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.DevAuthTransaction
import com.vidi.android.data.api.DevState
import com.vidi.android.data.api.DevSettings
import com.vidi.android.worker.DevSettingsRepository
import com.vidi.android.worker.DevControlException
import com.vidi.android.worker.devData
import kotlinx.coroutines.CancellationException
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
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
                AuthenticationScreen()
            }
        }

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() { finish() }
        })
    }

    private var portalToken: String? = null

    override fun onStop() {
        super.onStop()
        val token = portalToken ?: return
        portalToken = null
        kotlinx.coroutines.CoroutineScope(Dispatchers.IO).launch {
            runCatching { ApiClient.api.closeDevPortal(token) }
        }
        finish()
    }

    @Composable
    fun AuthenticationScreen() {
        var transaction by remember { mutableStateOf<DevAuthTransaction?>(null) }
        var error by remember { mutableStateOf("") }
        var busy by remember { mutableStateOf(false) }
        // Memory only, cleared for every submission and server-selected step.
        var passphrase by remember(transaction?.transaction_id, transaction?.current_factor_index) { mutableStateOf("") }
        val scope = rememberCoroutineScope()
        fun begin() { scope.launch {
            busy = true; error = ""
            try {
                val token = DeviceStore(this@DiagnosticActivity).deviceIdFlow.first()
                    ?: throw DevControlException("device_unavailable")
                ApiClient.updateDeviceId(token)
                transaction = ApiClient.api.beginDevAuth().devData()
            } catch (cancelled: CancellationException) { throw cancelled
            } catch (failure: Exception) { error = devErrorText(failure) }
            finally { busy = false }
        } }
        LaunchedEffect(Unit) { begin() }
        val current = transaction
        val factor = current?.let { runCatching { DevAuthOrchestrator.current(it) }.getOrNull() }
        if (current?.status == "completed" && !current.session.isNullOrBlank()) {
            portalToken = current.session
            LaunchedEffect(current.session) {
                val expires = java.time.Instant.parse(current.session_expires_at)
                delay((expires.toEpochMilli() - System.currentTimeMillis()).coerceAtLeast(0))
                finish()
            }
            DevPortal(current.session)
            return
        }
        if (factor?.id == "ring" && current != null) {
            PatternScreen(
                submit = { value -> factor.satisfy(this@DiagnosticActivity, current, value) },
                onSuccess = { transaction = it }, onFailure = { transaction = null },
            )
            return
        }
        BlackTerminal {
            Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.Center) {
                Text("VIDI / DEVELOPER ACCESS", color = TermGreen, fontFamily = FontFamily.Monospace)
                Spacer(Modifier.height(20.dp))
                if (current != null && factor != null) {
                    Text("Step ${current.current_factor_index + 1} of ${current.policy_snapshot.size}", color = TextMuted)
                    Text(current.policy_snapshot.joinToString(" → "), color = TextPrim)
                    Spacer(Modifier.height(16.dp))
                    Text(if (factor.legacy) "${factor.id} · Legacy" else "Security Key or Passkey", color = TermGreen)
                    if (factor.id == "passphrase") {
                        OutlinedTextField(
                            value = passphrase,
                            onValueChange = { passphrase = it },
                            label = { Text("Passphrase") },
                            visualTransformation = PasswordVisualTransformation(),
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedTextColor = TermGreen,
                                unfocusedTextColor = TermGreen,
                                disabledTextColor = TextMuted,
                                cursorColor = TermGreen,
                                focusedLabelColor = TermGreen,
                                unfocusedLabelColor = TextMuted,
                                focusedBorderColor = TermGreen,
                                unfocusedBorderColor = TextMuted,
                            ),
                            singleLine = true,
                            enabled = !busy,
                            modifier = Modifier.fillMaxWidth(),
                        )
                    }
                    Button(enabled = !busy && (factor.id != "passphrase" || passphrase.isNotEmpty()), onClick = {
                        val value = passphrase
                        passphrase = ""
                        scope.launch {
                            busy = true; error = ""
                            try { transaction = factor.satisfy(this@DiagnosticActivity, current, value)
                            } catch (cancelled: CancellationException) { throw cancelled
                            } catch (failure: Exception) { error = devErrorText(failure) }
                            finally { busy = false }
                        }
                    }) { Text(if (factor.id == "passphrase") "Verify passphrase" else "Use security key or passkey") }
                }
                if (busy) Text("[AUTH]   Contacting developer service...", color = TextMuted, fontFamily = FontFamily.Monospace)
                if (error.isNotBlank()) Text(error, color = AccentRed)
                TextButton(enabled = !busy, onClick = { transaction = null; begin() }) { Text("Start new authentication") }
                TextButton(onClick = { finish() }) { Text("Close") }
            }
        }
    }

    private fun devErrorText(failure: Exception): String = when ((failure as? DevControlException)?.code) {
        "passkey_cancelled" -> "Passkey request cancelled. Try again when ready."
        "no_compatible_credential" -> "No compatible developer credential. Check the app association or use another security key."
        "dev_access_blocked" -> "Developer access is blocked for this device."
        "transaction_expired", "transaction_used" -> "Authentication expired or was used. Start again."
        "unexpected_factor" -> "Authentication state changed. Start again."
        "invalid_ring" -> "Incorrect ring pattern."
        "invalid_passphrase" -> "Incorrect passphrase."
        "factor_not_configured" -> "This authentication factor is not configured. Contact a developer."
        "webauthn_validation_failed" -> "Passkey verification failed. Use an active developer account's credential."
        "stale_revision" -> "A newer setting exists. Refresh and try again."
        "portal_session_expired", "portal_session_required" -> "Portal authorization expired. Close and authenticate again."
        "rp_app_association_unavailable" -> "Passkey app association is not configured. Contact a developer."
        "authentication_rate_limited" -> "Too many attempts. Wait five minutes before trying again."
        else -> "Developer service unavailable or device application failed. Retry when connected."
    }

    @Composable
    fun PatternScreen(submit: suspend (String) -> DevAuthTransaction, onSuccess: (DevAuthTransaction) -> Unit, onFailure: () -> Unit) {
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
                try {
                    onSuccess(submit(DevPortalPatternPolicy.serialize(submittedPattern)))
                } catch (cancelled: CancellationException) { throw cancelled
                } catch (failure: Exception) {
                    recordFailedAttempt()
                    inputMessage = devErrorText(failure)
                } finally { isVerifying = false }
            }
        }

        BlackTerminal {
            Column(
                modifier = Modifier.fillMaxSize(),
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.Center,
            ) {
                Text(
                    "[AUTH]   Ring factor · Legacy",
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
    fun DevPortal(session: String) {
        val repository = remember { DevSettingsRepository(this@DiagnosticActivity) }
        val scope = rememberCoroutineScope()
        var state by remember { mutableStateOf<DevState?>(null) }
        var busy by remember { mutableStateOf(false) }
        var error by remember { mutableStateOf("") }
        fun refresh() { scope.launch {
            busy = true
            try { state = repository.reconcile(); error = ""
            } catch (cancelled: CancellationException) { throw cancelled
            } catch (failure: Exception) { error = devErrorText(failure) }
            finally { busy = false }
        } }
        LaunchedEffect(Unit) { refresh() }
        LaunchedEffect(Unit) { while (true) { delay(15_000); if (!busy) refresh() } }
        fun update(settings: DevSettings) {
            val revision = state?.revision ?: return
            if (busy) return
            scope.launch {
                busy = true
                try { state = repository.mutate(session, revision, settings); error = ""
                } catch (cancelled: CancellationException) { throw cancelled
                } catch (failure: Exception) { error = devErrorText(failure)
                } finally { busy = false }
            }
        }
        Column(Modifier.fillMaxSize().background(BgDark).verticalScroll(rememberScrollState()).padding(24.dp),
            verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Text(DiagnosticText.portalLabel, color = AccentBlue, fontFamily = FontFamily.Monospace)
            Text(DiagnosticText.consoleTitle, color = TextPrim, fontSize = 22.sp)
            Text("Authorized for this portal session · 5 minutes", color = TextMuted)
            Text("Changes require a connection and synchronize with Core.", color = TextMuted)
            if (busy) Text("Synchronizing settings...", color = TextMuted)
            if (error.isNotBlank()) Text(error, color = AccentRed)
            val current = state
            if (current != null) {
                val settings = current.desired
                Text("Revision ${current.revision} · ${current.status}", color = AccentGreen)
                DevCard(DiagnosticText.devModeTitle, DiagnosticText.devModeSubtitle) {
                    Switch(settings.dev_mode, { update(settings.copy(dev_mode = it)) }, enabled = !busy)
                }
                DevCard(DiagnosticText.bypassBlockingTitle, DiagnosticText.bypassBlockingSubtitle) {
                    Switch(settings.bypass_blocking, { update(settings.copy(bypass_blocking = it)) }, enabled = !busy)
                }
                DevCard(DiagnosticText.stealthModeTitle, DiagnosticText.stealthModeSubtitle) {
                    Switch(settings.stealth_mode, { update(settings.copy(stealth_mode = it)) }, enabled = !busy)
                    Text(DiagnosticText.hiddenAppsLabel, color = TextMuted)
                    HiddenAppsList(settings.hidden_packages.toSet()) { pkg, checked ->
                        if (!busy) update(settings.copy(hidden_packages =
                            (if (checked) settings.hidden_packages + pkg else settings.hidden_packages - pkg).distinct().sorted()))
                    }
                }
                com.vidi.android.ui.screens.VpnDiagnostics()
            }
            TextButton(enabled = !busy, onClick = { refresh() }) { Text("Refresh state") }
            TextButton(onClick = { finish() }) { Text("Close portal") }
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

}
