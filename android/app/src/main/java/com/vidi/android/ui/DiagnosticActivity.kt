package com.vidi.android.ui

import android.content.Intent
import android.os.Bundle
import android.view.WindowManager
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import com.vidi.android.BuildConfig
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.api.DevModeRequest
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.worker.VidiVpnService
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlin.math.max

// ── Colour palette ────────────────────────────────────────────────────────────
private val BgDark      = Color(0xFF0A0E1A)
private val BgCard      = Color(0xFF111827)
private val AccentBlue  = Color(0xFF3B82F6)
private val AccentGreen = Color(0xFF10B981)
private val AccentRed   = Color(0xFFEF4444)
private val TextPrim    = Color(0xFFE5E7EB)
private val TextMuted   = Color(0xFF6B7280)
private val TermGreen   = Color(0xFF00FF00)

class DiagnosticActivity : ComponentActivity() {

    companion object {
        private const val DEV_PIN = "14278"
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
                var gameState by remember { mutableStateOf("intro") }

                when (gameState) {
                    "intro"    -> TerminalIntro(onComplete = { gameState = "password" })
                    "password" -> PasswordScreen(
                        onSuccess = { gameState = "pin" },
                        onFailure = { gameState = "denied" }
                    )
                    "pin"      -> PinScreen(
                        onSuccess = { gameState = "portal" },
                        onFailure = { gameState = "denied" }
                    )
                    "portal"   -> DevPortal()
                    "denied"   -> DeniedScreen()
                }
            }
        }

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() { finish() }
        })
    }

    // ── Terminal intro ─────────────────────────────────────────────────────────

    @Composable
    fun TerminalIntro(onComplete: () -> Unit) {
        var text by remember { mutableStateOf("") }
        LaunchedEffect(Unit) {
            val lines = listOf(
                "[SYSTEM] Unauthorized access detected...",
                "[VIDI]   Entering developer mode..."
            )
            for (line in lines) {
                for (char in line) { text += char; delay(30) }
                text += "\n"
                delay(400)
            }
            delay(600)
            onComplete()
        }
        BlackTerminal {
            Text(text, color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
        }
    }

    // ── Password screen ────────────────────────────────────────────────────────

    @Composable
    fun PasswordScreen(onSuccess: () -> Unit, onFailure: () -> Unit) {
        var input by remember { mutableStateOf("") }
        val focusRequester = remember { FocusRequester() }
        val target = "keep going forward"

        BlackTerminal {
            Column {
                Text("[SYSTEM] Unauthorized access detected...", color = TermGreen.copy(alpha = 0.4f), fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                Spacer(Modifier.height(12.dp))
                Text("[VIDI]   Developer passphrase required:", color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                Spacer(Modifier.height(8.dp))
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("> whatever you do at the crossroads ", color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                    BasicTextField(
                        value = input,
                        onValueChange = { input = it },
                        modifier = Modifier.fillMaxWidth().focusRequester(focusRequester),
                        textStyle = TextStyle(color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp),
                        cursorBrush = SolidColor(TermGreen),
                        visualTransformation = PasswordVisualTransformation('*'),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                        keyboardActions = KeyboardActions(onDone = {
                            if (isFuzzyMatch(input, target)) onSuccess() else onFailure()
                        })
                    )
                }
            }
        }
        LaunchedEffect(Unit) { focusRequester.requestFocus() }
    }

    // ── Denied screen ──────────────────────────────────────────────────────────

    @Composable
    fun DeniedScreen() {
        LaunchedEffect(Unit) { delay(2000); finish() }
        BlackTerminal {
            Text("[SYSTEM] ACCESS DENIED. TERMINATING...", color = AccentRed, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
        }
    }

    // ── PIN screen ─────────────────────────────────────────────────────────────

    @Composable
    fun PinScreen(onSuccess: () -> Unit, onFailure: () -> Unit) {
        // Change this to your preferred 6-digit PIN.
        val correctPin = DEV_PIN

        var pin by remember { mutableStateOf("") }
        var attempts by remember { mutableStateOf(0) }
        var shake by remember { mutableStateOf(false) }

        LaunchedEffect(shake) {
            if (shake) { delay(500); shake = false }
        }

        BlackTerminal {
            Column(verticalArrangement = Arrangement.spacedBy(20.dp)) {
                Text("[VIDI]   Second factor required:", color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                Text("[VIDI]   Enter 5-digit developer PIN", color = TermGreen.copy(alpha = 0.6f), fontFamily = FontFamily.Monospace, fontSize = 12.sp)

                // PIN dots display
                Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                    repeat(5) { i ->
                        val filled = i < pin.length
                        Box(
                            modifier = Modifier
                                .size(14.dp)
                                .background(
                                    color = if (filled) TermGreen else TermGreen.copy(alpha = 0.2f),
                                    shape = androidx.compose.foundation.shape.CircleShape
                                )
                        )
                    }
                }

                // Numpad
                val keys = listOf(
                    listOf("1", "2", "3"),
                    listOf("4", "5", "6"),
                    listOf("7", "8", "9"),
                    listOf("⌫", "0", "✓")
                )
                keys.forEach { row ->
                    Row(horizontalArrangement = Arrangement.spacedBy(16.dp)) {
                        row.forEach { key ->
                            OutlinedButton(
                                onClick = {
                                    when (key) {
                                        "⌫" -> if (pin.isNotEmpty()) pin = pin.dropLast(1)
                                        "✓" -> {
                                            if (pin == correctPin) {
                                                onSuccess()
                                            } else {
                                                attempts++
                                                pin = ""
                                                shake = true
                                                if (attempts >= 3) onFailure()
                                            }
                                        }
                                        else -> if (pin.length < 5) {
                                            pin += key
                                            if (pin.length == 5) {
                                                // Auto-submit when 6 digits entered
                                                if (pin == correctPin) {
                                                    onSuccess()
                                                } else {
                                                    attempts++
                                                    pin = ""
                                                    shake = true
                                                    if (attempts >= 3) onFailure()
                                                }
                                            }
                                        }
                                    }
                                },
                                modifier = Modifier.size(64.dp),
                                colors = androidx.compose.material3.ButtonDefaults.outlinedButtonColors(
                                    contentColor = if (shake) AccentRed else TermGreen
                                ),
                                border = androidx.compose.foundation.BorderStroke(
                                    1.dp, if (shake) AccentRed else TermGreen.copy(alpha = 0.4f)
                                )
                            ) {
                                Text(key, fontFamily = FontFamily.Monospace, fontSize = 18.sp,
                                    color = if (shake) AccentRed else TermGreen)
                            }
                        }
                    }
                }

                if (attempts > 0) {
                    Text(
                        "[WARN]   ${3 - attempts} attempt(s) remaining",
                        color = AccentRed,
                        fontFamily = FontFamily.Monospace,
                        fontSize = 12.sp
                    )
                }
            }
        }
    }

    // ── Dev Portal ─────────────────────────────────────────────────────────────

    @Composable
    fun DevPortal() {
        val scope = rememberCoroutineScope()
        val deviceStore = remember { DeviceStore(this@DiagnosticActivity) }

        // Read persisted state
        val storedDevMode by deviceStore.devModeFlow.collectAsState(initial = false)
        var devMode by remember { mutableStateOf(false) }
        var initialized by remember { mutableStateOf(false) }

        // Sync from DataStore on first load
        LaunchedEffect(Unit) {
            devMode = deviceStore.devModeFlow.first()
            initialized = true
        }

        var statusMessage by remember { mutableStateOf("") }
        var isLoading by remember { mutableStateOf(false) }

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
                    .padding(24.dp),
                verticalArrangement = Arrangement.spacedBy(16.dp)
            ) {
                // Header
                Spacer(Modifier.height(8.dp))
                Text(
                    "// DEV PORTAL",
                    color = AccentBlue,
                    fontSize = 11.sp,
                    fontFamily = FontFamily.Monospace,
                    letterSpacing = 3.sp
                )
                Text(
                    "Vidi Developer Console",
                    color = TextPrim,
                    fontSize = 22.sp,
                    fontWeight = FontWeight.Bold
                )
                Text(
                    "v${BuildConfig.VERSION_NAME} · ${BuildConfig.BUILD_TYPE}",
                    color = TextMuted,
                    fontSize = 12.sp,
                    fontFamily = FontFamily.Monospace
                )

                HorizontalDivider(color = Color(0xFF1F2937), thickness = 1.dp)

                // Dev Mode card
                DevCard(title = "Dev Mode", subtitle = "Bypass Vidi VPN & suppress all scoring alerts") {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                if (devMode) "● ACTIVE — scoring suppressed" else "○ INACTIVE",
                                color = if (devMode) AccentGreen else TextMuted,
                                fontSize = 12.sp,
                                fontFamily = FontFamily.Monospace
                            )
                        }
                        Switch(
                            checked = devMode,
                            onCheckedChange = { newValue ->
                                if (!isLoading) {
                                    scope.launch {
                                        isLoading = true
                                        statusMessage = ""
                                        try {
                                            // If enabling, stop Vidi VPN first
                                            if (newValue) {
                                                val stopIntent = Intent(this@DiagnosticActivity, VidiVpnService::class.java)
                                                    .apply { action = "STOP" }
                                                startService(stopIntent)
                                            }
                                            // Tell the backend
                                            val resp = ApiClient.api.setDevMode(DevModeRequest(dev_mode = newValue))
                                            if (resp.isSuccessful || resp.code() == 200) {
                                                devMode = newValue
                                                deviceStore.saveDevMode(newValue)
                                                statusMessage = if (newValue) "✓ Dev mode enabled. Vidi VPN stopped." else "✓ Dev mode disabled."
                                                // If disabling, restart the VPN
                                                if (!newValue) {
                                                    val startIntent = Intent(this@DiagnosticActivity, VidiVpnService::class.java)
                                                    startForegroundService(startIntent)
                                                }
                                            } else {
                                                statusMessage = "✗ Backend error ${resp.code()}"
                                            }
                                        } catch (e: Exception) {
                                            statusMessage = "✗ Network error: ${e.message}"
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
                            color = if (statusMessage.startsWith("✓")) AccentGreen else AccentRed,
                            fontSize = 12.sp,
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.padding(top = 8.dp)
                        )
                    }
                }

                // Info card
                DevCard(title = "Device Info", subtitle = null) {
                    val deviceStore2 = remember { DeviceStore(this@DiagnosticActivity) }
                    val deviceId by deviceStore2.deviceIdFlow.collectAsState(initial = "—")
                    InfoRow("Device ID", deviceId ?: "—")
                    InfoRow("API Base", BuildConfig.API_BASE_URL)
                    InfoRow("Backend scoring", if (devMode) "SUPPRESSED" else "ACTIVE")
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
    fun BlackTerminal(content: @Composable () -> Unit) {
        Surface(modifier = Modifier.fillMaxSize(), color = Color.Black) {
            Box(modifier = Modifier.fillMaxSize().padding(32.dp)) { content() }
        }
    }

    // ── Fuzzy match ────────────────────────────────────────────────────────────

    private fun isFuzzyMatch(input: String, target: String): Boolean {
        val s1 = input.lowercase().filter { it.isLetter() }
        val s2 = target.lowercase().filter { it.isLetter() }
        if (s1 == s2) return true
        val distance = levenshtein(s1, s2)
        val maxLen = max(s1.length, s2.length)
        if (maxLen == 0) return false
        return 1.0 - (distance.toDouble() / maxLen.toDouble()) >= 0.82
    }

    private fun levenshtein(s1: String, s2: String): Int {
        val dp = Array(s1.length + 1) { IntArray(s2.length + 1) }
        for (i in 0..s1.length) dp[i][0] = i
        for (j in 0..s2.length) dp[0][j] = j
        for (i in 1..s1.length) {
            for (j in 1..s2.length) {
                val cost = if (s1[i - 1] == s2[j - 1]) 0 else 1
                dp[i][j] = minOf(dp[i - 1][j] + 1, dp[i][j - 1] + 1, dp[i - 1][j - 1] + cost)
            }
        }
        return dp[s1.length][s2.length]
    }
}
