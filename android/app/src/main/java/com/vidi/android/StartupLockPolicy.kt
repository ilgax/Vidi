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
    return if (lockState.lockedUntil == null) StartupLockAction.NONE else StartupLockAction.SHOW
}

internal fun startupLockCleanupRevision(
    lockState: StoredLockState,
    now: ZonedDateTime,
): Long? = lockState.revision.takeIf {
    startupLockAction(lockState, now) == StartupLockAction.CLEAR
}
