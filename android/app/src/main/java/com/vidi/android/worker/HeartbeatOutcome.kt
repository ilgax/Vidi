package com.vidi.android.worker

import kotlinx.coroutines.CancellationException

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

/** Only an authoritative successful check-in may trigger policy awareness. */
internal fun shouldRefreshMandatoryUpdatePolicy(outcome: CheckinOutcome): Boolean =
    outcome == CheckinOutcome.SUCCESS

/**
 * Keeps update awareness subordinate to monitoring. A failed policy request
 * is reported to the caller but never escapes into the heartbeat result.
 */
internal suspend fun runBestEffortMandatoryUpdateRefresh(
    refresh: suspend () -> Unit,
    onFailure: (Exception) -> Unit,
): Boolean = try {
    refresh()
    true
} catch (cancellation: CancellationException) {
    throw cancellation
} catch (exception: Exception) {
    onFailure(exception)
    false
}
