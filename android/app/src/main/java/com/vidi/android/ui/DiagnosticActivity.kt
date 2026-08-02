package com.vidi.android.ui

import android.content.Intent
import android.os.Bundle
import android.util.Log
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
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.res.stringResource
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
import com.vidi.android.worker.VidiVpnService
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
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
                var savedPassphrase by remember { mutableStateOf("") }
                var devPortalProof by remember { mutableStateOf<String?>(null) }

                when (gameState) {
                    "password" -> PasswordScreen(
                        onSuccess = { passphrase ->
                            savedPassphrase = passphrase
                            gameState = "pin"
                        },
                        onFailure = { gameState = "denied" }
                    )
                    "pin"      -> PinScreen(
                        passphrase = savedPassphrase,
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
                            devPortalProof = null
                            savedPassphrase = ""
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
        val scope = rememberCoroutineScope()
        val context = LocalContext.current

        val fullPrompt = stringResource(R.string.diagnostic_password_prompt)
        var animatedPrompt by remember { mutableStateOf("") }
        var isPromptReady by remember { mutableStateOf(false) }

        LaunchedEffect(Unit) {
            for (char in fullPrompt) {
                animatedPrompt += char
                delay(30)
            }
            isPromptReady = true
            focusRequester.requestFocus()
        }

        BlackTerminal {
            Column {
                Text(stringResource(R.string.diagnostic_terminal_unauthorized), color = TermGreen.copy(alpha = 0.4f), fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                Spacer(Modifier.height(12.dp))
                Text(stringResource(R.string.diagnostic_passphrase_required), color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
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
                            keyboardActions = KeyboardActions(onDone = {
                                if (!isVerifying && input.isNotEmpty()) {
                                    isVerifying = true
                                    isVerifying = false
                                    onSuccess(input)
                                }
                            })
                        )
                    }
                }
            }
        }
    }

    // ── Denied screen ──────────────────────────────────────────────────────────

    @Composable
    fun DeniedScreen() {
        LaunchedEffect(Unit) { delay(2000); finish() }
        BlackTerminal {
            Text(stringResource(R.string.diagnostic_access_denied), color = AccentRed, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
        }
    }

    // ── PIN screen ─────────────────────────────────────────────────────────────

    @Composable
    fun PinScreen(passphrase: String, onSuccess: (String) -> Unit, onFailure: () -> Unit) {
        var pin by remember { mutableStateOf("") }
        var attempts by remember { mutableStateOf(0) }
        var shake by remember { mutableStateOf(false) }
        var isVerifying by remember { mutableStateOf(false) }
        val scope = rememberCoroutineScope()
        val context = LocalContext.current

        LaunchedEffect(shake) {
            if (shake) { delay(500); shake = false }
        }

        BlackTerminal {
            Column(verticalArrangement = Arrangement.spacedBy(20.dp)) {
                Text(stringResource(R.string.diagnostic_second_factor_required), color = TermGreen, fontFamily = FontFamily.Monospace, fontSize = 13.sp)
                Text(stringResource(R.string.diagnostic_pin_prompt), color = TermGreen.copy(alpha = 0.6f), fontFamily = FontFamily.Monospace, fontSize = 12.sp)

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
                                            if (!isVerifying && pin.isNotEmpty()) {
                                                isVerifying = true
                                                scope.launch {
                                                    val result = verifyDevPortal(context, passphrase, pin)
                                                    isVerifying = false
                                                    if (result != null) onSuccess(result)
                                                    else {
                                                        attempts++
                                                        pin = ""
                                                        shake = true
                                                        if (attempts >= 3) onFailure()
                                                    }
                                                }
                                            }
                                        }
                                        else -> if (pin.length < 5) {
                                            pin += key
                                            if (pin.length == 5 && !isVerifying) {
                                                isVerifying = true
                                                scope.launch {
                                                    val result = verifyDevPortal(context, passphrase, pin)
                                                    isVerifying = false
                                                    if (result != null) onSuccess(result)
                                                    else {
                                                        attempts++
                                                        pin = ""
                                                        shake = true
                                                        if (attempts >= 3) onFailure()
                                                    }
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
                        stringResource(R.string.diagnostic_attempts_remaining, 3 - attempts),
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
    fun DevPortal(
        proof: String?,
        onProofConsumed: () -> Unit,
        onAuthorizationRequired: () -> Unit,
    ) {
        val scope = rememberCoroutineScope()
        val deviceStore = remember { DeviceStore(this@DiagnosticActivity) }
        val context = LocalContext.current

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
                    stringResource(R.string.diagnostic_dev_portal_label),
                    color = AccentBlue,
                    fontSize = 11.sp,
                    fontFamily = FontFamily.Monospace,
                    letterSpacing = 3.sp
                )
                Text(
                    stringResource(R.string.diagnostic_developer_console_title),
                    color = TextPrim,
                    fontSize = 22.sp,
                    fontWeight = FontWeight.Bold
                )
                Text(
                    stringResource(R.string.diagnostic_version, BuildConfig.VERSION_NAME, BuildConfig.BUILD_TYPE),
                    color = TextMuted,
                    fontSize = 12.sp,
                    fontFamily = FontFamily.Monospace
                )

                HorizontalDivider(color = Color(0xFF1F2937), thickness = 1.dp)

                // Dev Mode card
                DevCard(
                    title = stringResource(R.string.diagnostic_dev_mode_title),
                    subtitle = stringResource(R.string.diagnostic_dev_mode_subtitle),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Column(Modifier.weight(1f)) {
                            Text(
                                stringResource(
                                    if (devMode) {
                                        R.string.diagnostic_dev_mode_active
                                    } else {
                                        R.string.diagnostic_dev_mode_inactive
                                    },
                                ),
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
                                                
                                                // Adjust VPN based on new state
                                                if (newValue) {
                                                    val stopIntent = Intent(this@DiagnosticActivity, VidiVpnService::class.java)
                                                        .apply { action = "STOP" }
                                                    startService(stopIntent)
                                                    statusMessage = context.getString(R.string.diagnostic_dev_mode_enabled)
                                                } else {
                                                    val startIntent = Intent(this@DiagnosticActivity, VidiVpnService::class.java)
                                                    startForegroundService(startIntent)
                                                    statusMessage = context.getString(R.string.diagnostic_dev_mode_disabled)
                                                }
                                            } else {
                                                statusMessage = context.getString(
                                                    R.string.diagnostic_backend_error,
                                                    resp.code(),
                                                )
                                            }
                                        } catch (e: Exception) {
                                            statusMessage = context.getString(
                                                R.string.diagnostic_network_error,
                                                e.message ?: context.getString(R.string.error_unknown),
                                            )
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
                            color = if (statusMessage.startsWith("✓")) AccentGreen else AccentRed,
                            fontSize = 12.sp,
                            fontFamily = FontFamily.Monospace,
                            modifier = Modifier.padding(top = 8.dp)
                        )
                    }
                }

                // Info card
                DevCard(title = stringResource(R.string.diagnostic_device_info_title), subtitle = null) {
                    val deviceStore2 = remember { DeviceStore(this@DiagnosticActivity) }
                    val unassigned = stringResource(R.string.diagnostic_unassigned)
                    val deviceId by deviceStore2.deviceIdFlow.collectAsState(initial = unassigned)
                    InfoRow(stringResource(R.string.diagnostic_device_id_label), deviceId ?: unassigned)
                    InfoRow(stringResource(R.string.diagnostic_api_base_label), BuildConfig.API_BASE_URL)
                    InfoRow(
                        stringResource(R.string.diagnostic_backend_scoring_label),
                        stringResource(
                            if (devMode) {
                                R.string.diagnostic_backend_scoring_suppressed
                            } else {
                                R.string.diagnostic_backend_scoring_active
                            },
                        ),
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
    fun BlackTerminal(content: @Composable () -> Unit) {
        Surface(modifier = Modifier.fillMaxSize(), color = Color.Black) {
            Box(modifier = Modifier.fillMaxSize().padding(32.dp)) { content() }
        }
    }

    private suspend fun verifyDevPortal(context: android.content.Context, passphrase: String, pin: String): String? {
        return try {
            val response = withContext(Dispatchers.IO) {
                ApiClient.api.devPortalAuth(
                    com.vidi.android.data.api.DevPortalAuthRequest(passphrase, pin)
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
