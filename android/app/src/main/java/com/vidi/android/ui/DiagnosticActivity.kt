package com.vidi.android.ui

import android.annotation.SuppressLint
import android.os.Bundle
import android.view.WindowManager
import android.webkit.WebChromeClient
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.core.view.WindowCompat
import androidx.core.view.WindowInsetsCompat
import androidx.core.view.WindowInsetsControllerCompat
import kotlinx.coroutines.delay
import kotlin.math.max

class DiagnosticActivity : ComponentActivity() {

    @SuppressLint("SetJavaScriptEnabled")
    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)

        WindowCompat.setDecorFitsSystemWindows(window, false)
        val controller = WindowInsetsControllerCompat(window, window.decorView)
        controller.hide(WindowInsetsCompat.Type.systemBars())
        controller.systemBarsBehavior = WindowInsetsControllerCompat.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE
        window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON)

        setContent {
            MaterialTheme {
                var gameState by remember { mutableStateOf("intro") } // intro, password, loading, game, denied
                
                when (gameState) {
                    "intro" -> WatcherIntro(onComplete = { gameState = "password" })
                    "password" -> PasswordScreen(
                        onSuccess = { gameState = "loading" },
                        onFailure = { gameState = "denied" }
                    )
                    "loading" -> LoadingSequence(onComplete = { gameState = "game" })
                    "game" -> AndroidWebView()
                    "denied" -> DeniedScreen()
                }
            }
        }

        onBackPressedDispatcher.addCallback(this, object : OnBackPressedCallback(true) {
            override fun handleOnBackPressed() {
                finish()
            }
        })
    }

    @Composable
    fun WatcherIntro(onComplete: () -> Unit) {
        var text by remember { mutableStateOf("") }
        LaunchedEffect(Unit) {
            val line = "[SYSTEM] Unauthorized access detected..."
            for (char in line) {
                text += char
                delay(50)
            }
            delay(1000)
            onComplete()
        }

        BlackTerminal {
            Text(text, color = Color(0xFF00FF00), fontFamily = FontFamily.Monospace, fontSize = 14.sp)
        }
    }

    @Composable
    fun PasswordScreen(onSuccess: () -> Unit, onFailure: () -> Unit) {
        var input by remember { mutableStateOf("") }
        val focusRequester = remember { FocusRequester() }
        val target = "whatever you do at the crossroads keep going forward"

        BlackTerminal {
            Column {
                Text("[SYSTEM] Unauthorized access detected...", color = Color(0xFF00FF00).copy(alpha = 0.5f), fontFamily = FontFamily.Monospace, fontSize = 14.sp)
                Spacer(modifier = Modifier.height(8.dp))
                Text("[SYSTEM] PASSWORD REQUIRED:", color = Color(0xFF00FF00), fontFamily = FontFamily.Monospace, fontSize = 14.sp)
                
                Row(verticalAlignment = Alignment.CenterVertically) {
                    Text("> ", color = Color(0xFF00FF00), fontFamily = FontFamily.Monospace, fontSize = 14.sp)
                    BasicTextField(
                        value = input,
                        onValueChange = { input = it },
                        modifier = Modifier.fillMaxWidth().focusRequester(focusRequester),
                        textStyle = TextStyle(color = Color(0xFF00FF00), fontFamily = FontFamily.Monospace, fontSize = 14.sp),
                        cursorBrush = SolidColor(Color(0xFF00FF00)),
                        keyboardOptions = KeyboardOptions(imeAction = ImeAction.Done),
                        keyboardActions = KeyboardActions(onDone = {
                            if (isFuzzyMatch(input, target)) {
                                onSuccess()
                            } else {
                                onFailure()
                            }
                        })
                    )
                }
            }
        }

        LaunchedEffect(Unit) {
            focusRequester.requestFocus()
        }
    }

    @Composable
    fun LoadingSequence(onComplete: () -> Unit) {
        val lines = listOf(
            "[WATCHER] Decrypting Archive_Watcher_01...",
            "[WATCHER] Bypassing focus_layer.protocol...",
            "[SYSTEM] ACCESS GRANTED.",
            "[WATCHER] Running: DOOM_1993.sh"
        )
        var visibleLines by remember { mutableStateOf(emptyList<String>()) }
        
        LaunchedEffect(Unit) {
            for (line in lines) {
                delay(800)
                visibleLines = visibleLines + line
            }
            delay(1500)
            onComplete()
        }

        BlackTerminal {
            Column {
                Text("[SYSTEM] Unauthorized access detected...", color = Color(0xFF00FF00).copy(alpha = 0.5f), fontFamily = FontFamily.Monospace, fontSize = 14.sp)
                Spacer(modifier = Modifier.height(12.dp))
                visibleLines.forEach { line ->
                    Text(line, color = Color(0xFF00FF00), fontFamily = FontFamily.Monospace, fontSize = 14.sp, modifier = Modifier.padding(bottom = 4.dp))
                }
            }
        }
    }

    @Composable
    fun DeniedScreen() {
        LaunchedEffect(Unit) {
            delay(2000)
            finish()
        }
        BlackTerminal {
            Text("[SYSTEM] ACCESS DENIED. TERMINATING...", color = Color.Red, fontFamily = FontFamily.Monospace, fontSize = 14.sp)
        }
    }

    @Composable
    fun BlackTerminal(content: @Composable () -> Unit) {
        Surface(modifier = Modifier.fillMaxSize(), color = Color.Black) {
            Box(modifier = Modifier.fillMaxSize().padding(32.dp)) {
                content()
            }
        }
    }

    private fun isFuzzyMatch(input: String, target: String): Boolean {
        val s1 = input.lowercase().filter { it.isLetter() }
        val s2 = target.lowercase().filter { it.isLetter() }
        if (s1 == s2) return true
        val distance = levenshtein(s1, s2)
        val maxLen = max(s1.length, s2.length)
        if (maxLen == 0) return false
        val similarity = 1.0 - (distance.toDouble() / maxLen.toDouble())
        return similarity >= 0.82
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

    @SuppressLint("SetJavaScriptEnabled")
    @Composable
    fun AndroidWebView() {
        var progress by remember { mutableStateOf(0) }
        val context = androidx.compose.ui.platform.LocalContext.current
        
        val webView = remember {
            WebView(context).apply {
                settings.apply {
                    javaScriptEnabled = true
                    domStorageEnabled = true
                    databaseEnabled = true
                    useWideViewPort = true
                    loadWithOverviewMode = true
                    mediaPlaybackRequiresUserGesture = false
                    allowFileAccess = true
                    userAgentString = "Mozilla/5.0 (Linux; Android 13; Pixel Tablet) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36"
                }
                
                webChromeClient = object : WebChromeClient() {
                    override fun onProgressChanged(view: WebView?, newProgress: Int) {
                        progress = newProgress
                    }
                }

                webViewClient = object : WebViewClient() {
                    override fun onPageFinished(view: WebView?, url: String?) {
                        progress = 100
                    }
                }

                // DIEKMANN.GITHUB.IO is a direct, stable port with touch buttons and NO redirects
                loadUrl("https://diekmann.github.io/wasm-fizzbuzz/doom/")
            }
        }
        
        Box(modifier = Modifier.fillMaxSize()) {
            androidx.compose.ui.viewinterop.AndroidView(
                factory = { webView },
                modifier = Modifier.fillMaxSize()
            )
            
            if (progress < 100) {
                LinearProgressIndicator(
                    progress = { progress / 100f },
                    modifier = Modifier.fillMaxWidth().align(Alignment.TopCenter),
                    color = Color(0xFF00FF00),
                    trackColor = Color.Black
                )
            }
        }
    }
}
