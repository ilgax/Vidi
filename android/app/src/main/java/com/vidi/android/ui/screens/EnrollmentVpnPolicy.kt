package com.vidi.android.ui.screens

internal suspend fun persistIdentityThenStartVpn(
    deviceId: String,
    persistIdentity: suspend () -> Unit,
    startVpn: () -> Unit,
): Throwable? {
    require(deviceId.isNotBlank()) { "device identity must not be blank" }
    persistIdentity()
    return runCatching(startVpn).exceptionOrNull()
}
