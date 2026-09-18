package com.vidi.android.worker

internal enum class AppBlockReadiness {
    READY,
    USAGE_ACCESS_REQUIRED,
    OVERLAY_PERMISSION_REQUIRED,
}

internal object AppBlockReadinessPolicy {
    fun resolve(
        usageAccessState: String,
        overlayAllowed: Boolean,
        accessibilityAvailable: Boolean = false,
    ): AppBlockReadiness = when {
        usageAccessState != "allowed" && !accessibilityAvailable -> AppBlockReadiness.USAGE_ACCESS_REQUIRED
        !overlayAllowed -> AppBlockReadiness.OVERLAY_PERMISSION_REQUIRED
        else -> AppBlockReadiness.READY
    }
}
