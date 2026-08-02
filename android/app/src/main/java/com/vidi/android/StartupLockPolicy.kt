package com.vidi.android

import com.vidi.android.data.local.StoredLockState
import java.time.ZonedDateTime

internal enum class StartupLockAction {
    NONE,
    SHOW,
    CLEAR,
}

internal fun startupLockAction(
    lockState: StoredLockState,
    now: ZonedDateTime,
): StartupLockAction {
    val lockedUntil = lockState.lockedUntil ?: return StartupLockAction.NONE
    if (lockedUntil == "indefinite") {
        return StartupLockAction.SHOW
    }
    return runCatching {
        if (ZonedDateTime.parse(lockedUntil).isAfter(now)) {
            StartupLockAction.SHOW
        } else {
            StartupLockAction.CLEAR
        }
    }.getOrDefault(StartupLockAction.CLEAR)
}

internal fun startupLockCleanupRevision(
    lockState: StoredLockState,
    now: ZonedDateTime,
): Long? = lockState.revision.takeIf {
    startupLockAction(lockState, now) == StartupLockAction.CLEAR
}
