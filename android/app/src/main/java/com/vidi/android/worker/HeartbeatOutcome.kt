package com.vidi.android.worker

/**
 * Decisions for Android heartbeat check-in responses.
 *
 * HTTP 404 is the ONLY response that authoritatively means "this device was
 * removed on the server": it triggers local shutdown (clear identity, cancel
 * heartbeat work, stop the VPN).
 *
 * Every other failure — 503/5xx backend outages, 4xx client problems,
 * transport exceptions — must NEVER clear local enrollment: the worker
 * simply retries and keeps identity, heartbeat scheduling and the VPN
 * intact.
 */
internal fun checkinOutcomeFor(code: Int, isSuccessful: Boolean): CheckinOutcome {
    if (isSuccessful) return CheckinOutcome.SUCCESS
    return if (code == 404) CheckinOutcome.DEVICE_REMOVED else CheckinOutcome.RETRY
}

internal enum class CheckinOutcome {
    SUCCESS,
    DEVICE_REMOVED,
    RETRY,
}
