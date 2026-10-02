package com.vidi.android.ui

import android.content.pm.PackageManager
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.animateContentSize
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Search
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.DevAuthTransaction
import com.vidi.android.data.api.DevState
import com.vidi.android.data.api.DevSettings
import com.vidi.android.ui.theme.LocalVidiPalette
import com.vidi.android.ui.theme.Reveal
import com.vidi.android.ui.theme.StatusDot
import com.vidi.android.ui.theme.VidiCard
import com.vidi.android.ui.theme.VidiMark
import com.vidi.android.ui.theme.VidiTheme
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

/** Developer-only copy; intentionally not localized. */
private object DiagnosticText {
    const val badge = "Developer"
    const val accessTitle = "Developer access"
    const val accessSubtitle = "Confirm it's you to open the developer console."
    const val patternTitle = "Draw the ring pattern"
    const val patternPrompt = "Start at the top and go clockwise."
    const val consoleTitle = "Developer console"
    const val consoleSubtitle = "This session ends after 5 minutes. Changes sync with Core."
    const val devModeTitle = "Dev mode"
    const val devModeSubtitle = "Bypass the Vidi VPN and suppress scoring alerts."
    const val bypassBlockingTitle = "Bypass blocking"
    const val bypassBlockingSubtitle = "Temporarily turn off app and notification blocking on this device."
    const val stealthModeTitle = "Stealth mode"
    const val stealthModeSubtitle = "Leave selected apps out of DNS monitoring and screen time."
    const val hiddenAppsLabel = "Hidden apps"
    const val searchApps = "Search apps or packages"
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

internal fun devErrorText(failure: Exception): String {
    val detail = (failure as? DevControlException)?.detail
        ?: failure.takeIf { it !is DevControlException }?.let { "${it.javaClass.simpleName}: ${it.message.orEmpty()}" }
    return devErrorMessage(failure) + (detail?.takeIf { it.isNotBlank() }?.let { "\n\nDetails: $it" } ?: "")
}

private fun devErrorMessage(failure: Exception): String = when ((failure as? DevControlException)?.code) {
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
    "passkey_interrupted" -> "Passkey request was interrupted. Try again."
    "passkey_provider_unavailable" -> "Passkeys aren't available on this device. Update Google Play services and try again."
    "passkey_not_allowed" -> "The security key or passkey didn't return a developer credential. Use a key registered to an active developer account."
    "passkey_failed" -> "The security key or passkey request failed. Try again or use another key."
    "passkey_service_unavailable" -> "Passkey verification is unavailable. Retry when connected."
    "developer_required" -> "This credential isn't registered to an active developer account."
    else -> "Developer service unavailable or device application failed. Retry when connected."
}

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
            VidiTheme {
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
        DevAccessContent(
            steps = current?.policy_snapshot.orEmpty(),
            stepIndex = current?.current_factor_index ?: 0,
            factorId = factor?.id,
            legacy = factor?.legacy == true,
            passphrase = passphrase,
            onPassphraseChange = { passphrase = it },
            busy = busy,
            error = error,
            onContinue = {
                val value = passphrase
                passphrase = ""
                if (current != null && factor != null) scope.launch {
                    busy = true; error = ""
                    try { transaction = factor.satisfy(this@DiagnosticActivity, current, value)
                    } catch (cancelled: CancellationException) { throw cancelled
                    } catch (failure: Exception) { error = devErrorText(failure) }
                    finally { busy = false }
                }
            },
            onRestart = { transaction = null; begin() },
            onClose = { finish() },
        )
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
                inputMessage = "${3 - attempts} attempt(s) remaining"
            }
        }

        fun submitPattern() {
            val submittedPattern = pattern
            pattern = emptyList()
            dragPosition = null

            if (isVerifying) return
            if (!DevPortalPatternPolicy.isValid(submittedPattern)) {
                inputMessage = "Use at least ${DevPortalPatternPolicy.MIN_POINTS} points."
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

        RingPatternContent(
            pattern = pattern,
            ringPoints = ringPoints,
            dragPosition = dragPosition,
            shake = shake,
            verifying = isVerifying,
            message = inputMessage,
            attemptsLeft = if (attempts > 0) 3 - attempts else null,
            onClear = {
                if (!isVerifying) {
                    pattern = emptyList()
                    dragPosition = null
                    inputMessage = ""
                }
            },
            onClose = { finish() },
            modifier = Modifier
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
                                pointsCrossed(position, position, ringPoints, hitRadius).forEach { point ->
                                    pattern = DevPortalPatternPolicy.appendPoint(pattern, point)
                                }
                                dragPosition = position
                            }
                        },
                        onDrag = { change, _ ->
                            if (!isVerifying) {
                                val previous = lastPointer ?: change.position
                                pointsCrossed(previous, change.position, ringPoints, hitRadius).forEach { point ->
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
        )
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
        val installedApps = remember {
            packageManager.getInstalledApplications(0)
                .filter { it.packageName.isNotBlank() && it.packageName != packageName }
                .map { app -> StealthAppOption(packageName = app.packageName, displayName = appLabelFor(app.packageName)) }
                .sortedBy { it.displayName.lowercase() }
        }
        DevPortalContent(
            state = state,
            busy = busy,
            error = error,
            installedApps = installedApps,
            onUpdate = ::update,
            onRefresh = ::refresh,
            onClose = { finish() },
            diagnostics = {
                Column {
                    com.vidi.android.ui.screens.VpnDiagnostics()
                    Spacer(Modifier.height(24.dp))
                    com.vidi.android.ui.screens.AppLogs()
                }
            },
        )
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
}

// ── Stateless developer UI ──────────────────────────────────────────────────

/** Shared frame: brand mark, a "Developer" badge and a serif title. */
@Composable
internal fun DevScaffold(
    title: String,
    subtitle: String?,
    scrollable: Boolean = true,
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalVidiPalette.current
    Surface(Modifier.fillMaxSize(), color = palette.canvas) {
        Column(
            modifier = Modifier
                .fillMaxSize()
                .then(if (scrollable) Modifier.verticalScroll(rememberScrollState()) else Modifier)
                .padding(horizontal = 22.dp, vertical = 24.dp),
        ) {
            Reveal {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    VidiMark(size = 34.dp)
                    Spacer(Modifier.width(10.dp))
                    Text("Vidi", style = MaterialTheme.typography.headlineSmall)
                    Spacer(Modifier.weight(1f))
                    Text(
                        DiagnosticText.badge,
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.accent,
                        modifier = Modifier
                            .background(palette.accentSoft, CircleShape)
                            .padding(horizontal = 12.dp, vertical = 5.dp),
                    )
                }
            }
            Spacer(Modifier.height(28.dp))
            Reveal(60) {
                Column {
                    Text(title, style = MaterialTheme.typography.displaySmall)
                    if (subtitle != null) {
                        Spacer(Modifier.height(8.dp))
                        Text(subtitle, style = MaterialTheme.typography.bodyLarge, color = palette.muted)
                    }
                }
            }
            Spacer(Modifier.height(24.dp))
            content()
        }
    }
}

@Composable
private fun DevErrorCard(message: String) {
    val palette = LocalVidiPalette.current
    Surface(
        modifier = Modifier.fillMaxWidth(),
        shape = MaterialTheme.shapes.medium,
        color = palette.dangerSoft,
    ) {
        Text(
            message,
            color = palette.danger,
            style = MaterialTheme.typography.bodyMedium,
            modifier = Modifier.padding(horizontal = 18.dp, vertical = 14.dp),
        )
    }
}

private fun factorLabel(id: String): String = when (id) {
    "webauthn", "passkey" -> "Passkey"
    "passphrase" -> "Passphrase"
    "ring" -> "Ring pattern"
    else -> id.replaceFirstChar { it.uppercase() }
}

@Composable
internal fun DevAccessContent(
    steps: List<String>,
    stepIndex: Int,
    factorId: String?,
    legacy: Boolean,
    passphrase: String,
    onPassphraseChange: (String) -> Unit,
    busy: Boolean,
    error: String,
    onContinue: () -> Unit,
    onRestart: () -> Unit,
    onClose: () -> Unit,
) {
    val palette = LocalVidiPalette.current
    DevScaffold(DiagnosticText.accessTitle, DiagnosticText.accessSubtitle) {
        if (steps.isNotEmpty()) {
            Reveal(120) {
                VidiCard(Modifier.fillMaxWidth()) {
                    Column(Modifier.padding(20.dp).animateContentSize()) {
                        Text(
                            "Step ${stepIndex + 1} of ${steps.size}",
                            style = MaterialTheme.typography.labelMedium,
                            color = palette.muted,
                        )
                        Spacer(Modifier.height(12.dp))
                        steps.forEachIndexed { index, id ->
                            val done = index < stepIndex
                            val active = index == stepIndex
                            Row(
                                Modifier.fillMaxWidth().padding(vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                Box(
                                    Modifier
                                        .size(28.dp)
                                        .background(
                                            when {
                                                done -> palette.successSoft
                                                active -> palette.accent
                                                else -> palette.surfaceSubtle
                                            },
                                            CircleShape,
                                        ),
                                    contentAlignment = Alignment.Center,
                                ) {
                                    Text(
                                        if (done) "✓" else "${index + 1}",
                                        style = MaterialTheme.typography.labelMedium,
                                        color = when {
                                            done -> palette.success
                                            active -> palette.onAccent
                                            else -> palette.muted
                                        },
                                    )
                                }
                                Spacer(Modifier.width(12.dp))
                                Text(
                                    factorLabel(id) + if (active && legacy) " · legacy" else "",
                                    style = MaterialTheme.typography.titleSmall,
                                    color = if (active) palette.ink else palette.muted,
                                )
                            }
                        }
                        if (factorId == "passphrase") {
                            Spacer(Modifier.height(12.dp))
                            OutlinedTextField(
                                value = passphrase,
                                onValueChange = onPassphraseChange,
                                label = { Text("Passphrase") },
                                visualTransformation = PasswordVisualTransformation(),
                                keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Password),
                                singleLine = true,
                                enabled = !busy,
                                shape = MaterialTheme.shapes.small,
                                modifier = Modifier.fillMaxWidth(),
                            )
                        }
                        if (factorId != null) {
                            Spacer(Modifier.height(16.dp))
                            Button(
                                enabled = !busy && (factorId != "passphrase" || passphrase.isNotEmpty()),
                                onClick = onContinue,
                                modifier = Modifier.fillMaxWidth().height(54.dp),
                            ) {
                                Text(
                                    if (factorId == "passphrase") "Verify passphrase" else "Use security key or passkey",
                                    style = MaterialTheme.typography.titleMedium,
                                )
                            }
                        }
                    }
                }
            }
        }
        if (busy) {
            Spacer(Modifier.height(18.dp))
            Row(verticalAlignment = Alignment.CenterVertically) {
                CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = palette.accent)
                Spacer(Modifier.width(10.dp))
                Text("Contacting the developer service…", style = MaterialTheme.typography.bodyMedium, color = palette.muted)
            }
        }
        if (error.isNotBlank()) {
            Spacer(Modifier.height(16.dp))
            DevErrorCard(error)
        }
        Spacer(Modifier.height(20.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton(enabled = !busy, onClick = onRestart) { Text("Start again") }
            TextButton(onClick = onClose) { Text("Close") }
        }
    }
}

@Composable
internal fun RingPatternContent(
    pattern: List<Int>,
    ringPoints: List<Offset>,
    dragPosition: Offset?,
    shake: Boolean,
    verifying: Boolean,
    message: String,
    attemptsLeft: Int?,
    onClear: () -> Unit,
    onClose: () -> Unit,
    /** Applied to the ring pad, which receives the drawing gestures. */
    modifier: Modifier = Modifier,
) {
    val palette = LocalVidiPalette.current
    val lineColor by animateColorAsState(if (shake) palette.danger else palette.accent, label = "ring-line")
    val idle = palette.surfaceSubtle
    val outline = palette.line
    DevScaffold(DiagnosticText.patternTitle, DiagnosticText.patternPrompt) {
        VidiCard(Modifier.fillMaxWidth()) {
            Box(
                modifier = Modifier
                    .fillMaxWidth()
                    .aspectRatio(1f)
                    .then(modifier),
            ) {
                Canvas(Modifier.fillMaxSize()) {
                    val points = ringPoints.ifEmpty { ringPointOffsets(size) }
                    val center = Offset(size.width / 2f, size.height / 2f)
                    drawCircle(
                        color = outline,
                        center = center,
                        radius = min(size.width, size.height) * 0.36f,
                        style = Stroke(width = 1.5.dp.toPx()),
                    )
                    pattern.zipWithNext().forEach { (from, to) ->
                        val start = points.getOrNull(from)
                        val end = points.getOrNull(to)
                        if (start != null && end != null) {
                            drawLine(lineColor, start, end, strokeWidth = 5.dp.toPx(), cap = androidx.compose.ui.graphics.StrokeCap.Round)
                        }
                    }
                    val last = pattern.lastOrNull()?.let { points.getOrNull(it) }
                    if (last != null && dragPosition != null) {
                        drawLine(lineColor.copy(alpha = 0.5f), last, dragPosition, strokeWidth = 3.dp.toPx(), cap = androidx.compose.ui.graphics.StrokeCap.Round)
                    }
                    points.forEachIndexed { index, point ->
                        val selected = index in pattern
                        drawCircle(
                            color = if (selected) lineColor.copy(alpha = 0.16f) else idle,
                            center = point,
                            radius = 22.dp.toPx(),
                        )
                        drawCircle(
                            color = if (selected) lineColor else outline,
                            center = point,
                            radius = if (selected) 11.dp.toPx() else 8.dp.toPx(),
                        )
                    }
                }
            }
        }
        Spacer(Modifier.height(16.dp))
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            if (verifying) {
                CircularProgressIndicator(Modifier.size(18.dp), strokeWidth = 2.dp, color = palette.accent)
                Spacer(Modifier.width(10.dp))
            }
            Text(
                if (verifying) "Checking pattern…" else "${pattern.size} point(s)",
                style = MaterialTheme.typography.bodyMedium,
                color = if (shake) palette.danger else palette.muted,
                modifier = Modifier.weight(1f),
            )
            TextButton(onClick = onClear, enabled = !verifying) { Text("Clear") }
        }
        if (message.isNotEmpty()) {
            Spacer(Modifier.height(8.dp))
            DevErrorCard(message)
        }
        if (attemptsLeft != null) {
            Spacer(Modifier.height(8.dp))
            Text(
                "$attemptsLeft attempt(s) left",
                style = MaterialTheme.typography.bodySmall,
                color = palette.danger,
            )
        }
        Spacer(Modifier.height(12.dp))
        TextButton(onClick = onClose) { Text("Close") }
    }
}

@Composable
internal fun DevPortalContent(
    state: DevState?,
    busy: Boolean,
    error: String,
    installedApps: List<StealthAppOption>,
    onUpdate: (DevSettings) -> Unit,
    onRefresh: () -> Unit,
    onClose: () -> Unit,
    diagnostics: @Composable () -> Unit,
) {
    val palette = LocalVidiPalette.current
    DevScaffold(DiagnosticText.consoleTitle, DiagnosticText.consoleSubtitle) {
        if (state != null) {
            Reveal(100) {
                Row(verticalAlignment = Alignment.CenterVertically) {
                    StatusDot(
                        color = if (state.status == "applied") palette.success else palette.attention,
                        pulse = busy,
                        size = 10.dp,
                    )
                    Text(
                        "Revision ${state.revision} · ${state.status}",
                        style = MaterialTheme.typography.labelLarge,
                        color = palette.muted,
                    )
                }
            }
            Spacer(Modifier.height(12.dp))
        }
        AnimatedVisibility(busy) {
            LinearProgressIndicator(
                modifier = Modifier.fillMaxWidth().padding(bottom = 12.dp).height(4.dp).clip(CircleShape),
                color = palette.accent,
                trackColor = palette.surfaceSubtle,
            )
        }
        if (error.isNotBlank()) {
            DevErrorCard(error)
            Spacer(Modifier.height(16.dp))
        }
        if (state != null) {
            val settings = state.desired
            Reveal(140) {
                VidiCard(Modifier.fillMaxWidth()) {
                    Column(Modifier.padding(vertical = 6.dp).animateContentSize()) {
                        DevSwitchRow(DiagnosticText.devModeTitle, DiagnosticText.devModeSubtitle, settings.dev_mode, !busy) {
                            onUpdate(settings.copy(dev_mode = it))
                        }
                        HorizontalDivider(color = palette.line)
                        DevSwitchRow(DiagnosticText.bypassBlockingTitle, DiagnosticText.bypassBlockingSubtitle, settings.bypass_blocking, !busy) {
                            onUpdate(settings.copy(bypass_blocking = it))
                        }
                        HorizontalDivider(color = palette.line)
                        DevSwitchRow(DiagnosticText.stealthModeTitle, DiagnosticText.stealthModeSubtitle, settings.stealth_mode, !busy) {
                            onUpdate(settings.copy(stealth_mode = it))
                        }
                        HiddenAppsSection(installedApps, settings.hidden_packages.toSet(), busy) { pkg, checked ->
                            if (!busy) onUpdate(settings.copy(hidden_packages =
                                (if (checked) settings.hidden_packages + pkg else settings.hidden_packages - pkg).distinct().sorted()))
                        }
                    }
                }
            }
            Spacer(Modifier.height(20.dp))
            Reveal(200) {
                VidiCard(Modifier.fillMaxWidth()) {
                    Box(Modifier.padding(20.dp)) { diagnostics() }
                }
            }
        }
        Spacer(Modifier.height(20.dp))
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            OutlinedButton(enabled = !busy, onClick = onRefresh) { Text("Refresh") }
            TextButton(onClick = onClose) { Text("Close console") }
        }
    }
}

@Composable
private fun DevSwitchRow(title: String, subtitle: String, checked: Boolean, enabled: Boolean, onChange: (Boolean) -> Unit) {
    val palette = LocalVidiPalette.current
    Row(
        Modifier.fillMaxWidth().padding(horizontal = 20.dp, vertical = 14.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Column(Modifier.weight(1f)) {
            Text(title, style = MaterialTheme.typography.titleMedium)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = palette.muted)
        }
        Spacer(Modifier.width(14.dp))
        Switch(checked = checked, onCheckedChange = onChange, enabled = enabled)
    }
}

@Composable
private fun HiddenAppsSection(
    allApps: List<StealthAppOption>,
    hiddenPackages: Set<String>,
    busy: Boolean,
    onToggle: (packageName: String, checked: Boolean) -> Unit,
) {
    val palette = LocalVidiPalette.current
    var searchQuery by remember { mutableStateOf("") }
    // Selected apps are listed first. The order is fixed when the list opens
    // or the search changes, so rows don't jump while boxes are ticked.
    val orderSnapshot = remember(allApps, searchQuery) { hiddenPackages }
    val apps = remember(allApps, searchQuery, orderSnapshot) {
        StealthAppPickerPolicy.selectedFirst(StealthAppPickerPolicy.filter(allApps, searchQuery), orderSnapshot)
    }
    Column(Modifier.padding(start = 20.dp, end = 12.dp, bottom = 12.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(DiagnosticText.hiddenAppsLabel, style = MaterialTheme.typography.labelLarge, color = palette.muted, modifier = Modifier.weight(1f))
            Text(
                "${hiddenPackages.size}",
                style = MaterialTheme.typography.labelMedium,
                color = palette.accent,
                modifier = Modifier
                    .padding(end = 8.dp)
                    .background(palette.accentSoft, CircleShape)
                    .padding(horizontal = 10.dp, vertical = 2.dp),
            )
        }
        Spacer(Modifier.height(10.dp))
        OutlinedTextField(
            value = searchQuery,
            onValueChange = { searchQuery = it },
            placeholder = { Text(DiagnosticText.searchApps) },
            leadingIcon = { Icon(Icons.Filled.Search, contentDescription = null) },
            singleLine = true,
            shape = MaterialTheme.shapes.small,
            modifier = Modifier.fillMaxWidth().padding(end = 8.dp),
        )
        if (apps.isEmpty()) {
            Text(
                if (searchQuery.isBlank()) "No installed apps found." else "No installed apps match this search.",
                style = MaterialTheme.typography.bodySmall,
                color = palette.muted,
                textAlign = TextAlign.Center,
                modifier = Modifier.fillMaxWidth().padding(vertical = 20.dp),
            )
        } else {
            LazyColumn(modifier = Modifier.fillMaxWidth().heightIn(max = 300.dp).padding(top = 6.dp)) {
                items(apps, key = { it.packageName }) { app ->
                    val hidden = app.packageName in hiddenPackages
                    Row(
                        modifier = Modifier.fillMaxWidth().padding(vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(app.displayName, style = MaterialTheme.typography.bodyMedium, maxLines = 1)
                            Text(
                                app.packageName,
                                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace, fontSize = 12.sp),
                                color = palette.muted,
                                maxLines = 1,
                            )
                        }
                        Checkbox(
                            checked = hidden,
                            enabled = !busy,
                            onCheckedChange = { checked -> onToggle(app.packageName, checked) },
                        )
                    }
                }
            }
        }
    }
}
