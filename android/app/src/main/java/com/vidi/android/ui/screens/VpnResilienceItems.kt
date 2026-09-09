package com.vidi.android.ui.screens

import android.content.Intent
import android.provider.Settings
import androidx.compose.foundation.layout.Column
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.*
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.stringResource
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.compose.ui.platform.LocalLifecycleOwner
import com.vidi.android.R
import com.vidi.android.worker.VidiVpnService
import com.vidi.android.worker.VpnRecoveryHealth
import com.vidi.android.worker.VpnResilienceStore
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import java.text.DateFormat
import java.util.Date

@Composable
private fun rememberVpnHealth(): Pair<VpnRecoveryHealth, () -> Unit> {
    val context = LocalContext.current
    val owner = LocalLifecycleOwner.current
    val active by VidiVpnService.connectionState.collectAsState()
    var revision by remember { mutableIntStateOf(0) }
    var health by remember { mutableStateOf(VpnRecoveryHealth()) }
    LaunchedEffect(active, revision) {
        health = withContext(Dispatchers.IO) { VpnResilienceStore.snapshot(context) }
    }
    DisposableEffect(owner) {
        val observer = LifecycleEventObserver { _, event -> if (event == Lifecycle.Event.ON_RESUME) revision++ }
        owner.lifecycle.addObserver(observer)
        onDispose { owner.lifecycle.removeObserver(observer) }
    }
    return health to { revision++ }
}

@Composable
internal fun AlwaysOnVpnSetup() {
    val context = LocalContext.current
    val (health, _) = rememberVpnHealth()
    Column {
        Text(stringResource(R.string.vpn_always_on_title), style = MaterialTheme.typography.bodyMedium)
        Text(stringResource(when (health.always_on_state) {
            "enabled" -> R.string.vpn_always_on_enabled
            "disabled" -> R.string.vpn_always_on_disabled
            "unsupported" -> R.string.vpn_always_on_unsupported
            else -> R.string.vpn_always_on_unverified
        }), style = MaterialTheme.typography.bodySmall)
        if (health.always_on_state != "unsupported") {
            TextButton(onClick = { context.startActivity(Intent(Settings.ACTION_VPN_SETTINGS)) }) {
                Text(stringResource(R.string.vpn_open_settings))
            }
        }
    }
}

@Composable
internal fun VpnDiagnostics() {
    val (h, refresh) = rememberVpnHealth()
    fun at(value: Long?): String = value?.let { DateFormat.getDateTimeInstance().format(Date(it)) } ?: "unknown"
    Column {
        Text("Android VPN diagnostics", color = androidx.compose.ui.graphics.Color.White)
        TextButton(onClick = refresh) { Text("Refresh VPN diagnostics") }
        val lines = listOf(
            "Build: ${h.app_version} (${h.version_code}) / ${h.build_id}; API ${h.api_level}; recovery v${h.capability_version}",
            "Tunnel: ${h.tunnel_active}; service alive: ${h.service_present}; monitoring expected: ${h.monitoring_expected}",
            "Consent last observed: ${h.consent}",
            "Always-on: ${h.always_on_state}; last verified: ${h.always_on_last_verified}; lockdown: ${h.lockdown_last_verified}; ${at(h.verified_at_ms)}",
            "Last established: ${at(h.last_established_at_ms)}",
            "Last interruption: ${h.interruptions.lastOrNull()?.reason ?: "none"} / ${at(h.interruptions.lastOrNull()?.at_ms)}",
            "Last recovery: ${h.last_result ?: "none"}; next attempt: ${if (h.retry_at_ms > 0) at(h.retry_at_ms) else "ready"}",
            "Repeated interruptions: ${h.repeated_interruptions}; possible conflict: ${h.possible_vpn_conflict}",
        ) + h.history.asReversed().map { "${at(it.at_ms)} ${it.reason}: ${it.result}; retry ${it.retry_after_ms} ms" }
        lines.forEach { Text(it, style = MaterialTheme.typography.bodySmall, color = androidx.compose.ui.graphics.Color.LightGray) }
    }
}
