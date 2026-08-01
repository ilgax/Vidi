package com.vidi.android.worker

import java.time.Instant

internal enum class ScreenTimeWorkDecision {
    EXPIRED,
    RETRY,
    PERMISSION_DENIED,
    COLLECT,
}

internal object ScreenTimeWorkerPolicy {
    fun decide(
        now: Instant,
        expiresAt: Instant,
        networkAvailable: Boolean,
        deviceLocked: Boolean,
        usageAccessState: String,
    ): ScreenTimeWorkDecision = when {
        !now.isBefore(expiresAt) -> ScreenTimeWorkDecision.EXPIRED
        !networkAvailable -> ScreenTimeWorkDecision.RETRY
        usageAccessState == "denied" -> ScreenTimeWorkDecision.PERMISSION_DENIED
        deviceLocked -> ScreenTimeWorkDecision.RETRY
        usageAccessState != "allowed" -> ScreenTimeWorkDecision.RETRY
        else -> ScreenTimeWorkDecision.COLLECT
    }
}
