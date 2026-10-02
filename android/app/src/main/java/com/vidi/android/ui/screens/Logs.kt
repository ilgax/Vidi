package com.vidi.android.ui.screens

import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.FilterChip
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.vidi.android.ui.theme.LocalVidiPalette
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

internal const val APP_LOG_LINES = 600

/**
 * logcat arguments for this app's recent log. Without READ_LOGS an app only
 * sees its own UID's entries, which is exactly the scope wanted here.
 */
internal fun appLogCommand(warningsOnly: Boolean): List<String> =
    listOf("logcat", "-d", "-v", "time", "-t", APP_LOG_LINES.toString()) +
        if (warningsOnly) listOf("*:W") else emptyList()

internal fun cleanAppLog(raw: String): List<String> =
    raw.lineSequence().filter { it.isNotBlank() && !it.startsWith("--------- beginning of") }.toList()

private suspend fun readAppLog(warningsOnly: Boolean): List<String> = withContext(Dispatchers.IO) {
    runCatching {
        val process = ProcessBuilder(appLogCommand(warningsOnly)).redirectErrorStream(true).start()
        val output = process.inputStream.bufferedReader().use { it.readText() }
        process.waitFor()
        cleanAppLog(output)
    }.getOrElse { listOf("Unable to read app log: ${it.javaClass.simpleName}: ${it.message.orEmpty()}") }
}

/** VPN status followed by this app's recent logcat, for diagnosing without adb. */
internal fun combinedLogLines(vpn: List<String>, app: List<String>?): List<String> =
    listOf("== VPN ==") + vpn + listOf("", "== App log ==") +
        when {
            app == null -> listOf("Loading…")
            app.isEmpty() -> listOf("No log entries.")
            else -> app
        }

@Composable
internal fun Logs() {
    val palette = LocalVidiPalette.current
    val clipboard = LocalClipboardManager.current
    var warningsOnly by remember { mutableStateOf(false) }
    var revision by remember { mutableIntStateOf(0) }
    var appLines by remember { mutableStateOf<List<String>?>(null) }
    val (vpn, refreshVpn) = rememberVpnHealth()
    LaunchedEffect(warningsOnly, revision) { appLines = readAppLog(warningsOnly) }
    val lines = combinedLogLines(vpnDiagnosticLines(vpn), appLines)
    Column {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("Logs", style = MaterialTheme.typography.titleLarge, modifier = Modifier.weight(1f))
            TextButton(onClick = { revision++; refreshVpn() }) { Text("Refresh") }
            TextButton(onClick = { clipboard.setText(AnnotatedString(lines.joinToString("\n"))) }) { Text("Copy") }
        }
        FilterChip(
            selected = warningsOnly,
            onClick = { warningsOnly = !warningsOnly },
            label = { Text("App warnings and errors only") },
        )
        Spacer(Modifier.height(8.dp))
        Surface(
            color = palette.surfaceSubtle,
            shape = MaterialTheme.shapes.small,
            modifier = Modifier.fillMaxWidth(),
        ) {
            val vertical = rememberScrollState()
            LaunchedEffect(lines, vertical.maxValue) { vertical.scrollTo(vertical.maxValue) }
            SelectionContainer {
                Column(
                    Modifier
                        .heightIn(max = 420.dp)
                        .verticalScroll(vertical)
                        .horizontalScroll(rememberScrollState())
                        .padding(14.dp),
                ) {
                    Text(
                        lines.joinToString("\n"),
                        style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace, fontSize = 11.sp),
                        color = palette.ink,
                    )
                }
            }
        }
    }
}
