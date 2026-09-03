package com.vidi.android.worker

import android.content.Context

/**
 * Persists whether Vidi should keep monitoring VPN protection enabled.
 *
 * A missing value is treated as enabled for backwards compatibility with
 * already-enrolled installations. Explicit Vidi STOP and unenrollment write
 * the disabled state before tearing the service down.
 */
internal object VpnMonitoringExpectation {
    private const val PREFS_NAME = "vidi_vpn_recovery"
    private const val EXPECTED_ENABLED_KEY = "monitoring_expected_enabled"

    fun isExpected(context: Context): Boolean = context
        .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
        .getBoolean(EXPECTED_ENABLED_KEY, true)

    fun setExpected(context: Context, expected: Boolean) {
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .putBoolean(EXPECTED_ENABLED_KEY, expected)
            .commit()
    }
}
