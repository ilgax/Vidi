package com.vidi.android.worker

import android.content.Context
import android.os.Build
import com.vidi.android.BuildConfig
import kotlinx.serialization.encodeToString
import kotlinx.serialization.json.Json

/** One bounded snapshot; only allowlisted operational fields, never exception messages/payloads. */
internal object VpnResilienceStore {
    private val json = Json { ignoreUnknownKeys = true; encodeDefaults = true }
    private fun prefs(context: Context) = context.getSharedPreferences("vidi_vpn_resilience", Context.MODE_PRIVATE)

    @Synchronized
    fun read(context: Context): VpnRecoveryHealth = runCatching {
        json.decodeFromString<VpnRecoveryHealth>(prefs(context).getString("health", "{}")!!)
    }.getOrDefault(VpnRecoveryHealth())

    @Synchronized
    fun update(context: Context, transform: (VpnRecoveryHealth) -> VpnRecoveryHealth): VpnRecoveryHealth {
        val state = transform(read(context))
        prefs(context).edit().putString("health", json.encodeToString(state)).commit()
        return state
    }

    fun event(context: Context, reason: String, result: String, retryAfter: Long = 0) {
        val now = System.currentTimeMillis()
        update(context) { h -> h.append(VpnRecoveryEvent(
            now, reason, VidiVpnService.isServicePresent(), VidiVpnService.connectionState.value,
            VpnMonitoringExpectation.isExpected(context) && !ProtectionHealthCollector.devModeOverride,
            h.consent, h.always_on_last_verified, result, retryAfter,
        )) }
    }

    fun snapshot(context: Context): VpnRecoveryHealth {
        VidiVpnService.verifyAlwaysOn()
        val now = System.currentTimeMillis()
        return update(context) { previous ->
            val service = VidiVpnService.isServicePresent()
            val active = VidiVpnService.connectionState.value && service
            previous.copy(
                service_present = service, tunnel_active = active,
                monitoring_expected = VpnMonitoringExpectation.isExpected(context) && !ProtectionHealthCollector.devModeOverride,
                always_on_state = VpnResiliencePolicy.alwaysOnState(Build.VERSION.SDK_INT >= 29, active && previous.observation_available,
                    previous.always_on_last_verified, previous.verified_at_ms, now),
                observed_at_ms = now, app_version = BuildConfig.VERSION_NAME,
                version_code = BuildConfig.VERSION_CODE, build_id = BuildConfig.BUILD_ID,
                api_level = Build.VERSION.SDK_INT,
                recovery_notifications_enabled = VpnRecoveryNudgeNotification.canShow(context),
            ).observedHealthy(now)
        }
    }
}
