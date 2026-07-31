package com.vidi.android.worker

import com.vidi.android.data.api.DesiredLockState
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.LockExpiryPolicy
import kotlinx.coroutines.flow.first

internal data class LockReconcileResult(
    val applied: Boolean,
    val locked: Boolean,
    val until: String? = null,
    val message: String? = null,
    val imageUrl: String? = null,
)

internal object LockRevisionPolicy {
    fun shouldApplyFirebase(incoming: Long, current: Long): Boolean = incoming > current

    fun shouldApplyAuthoritative(incoming: Long, current: Long): Boolean = incoming >= current
}

internal class LockStateReconciler(private val store: DeviceStore) {
    suspend fun applyAuthoritative(state: DesiredLockState): LockReconcileResult =
        apply(state, authoritative = true)

    suspend fun applyFirebase(state: DesiredLockState): LockReconcileResult =
        apply(state, authoritative = false)

    suspend fun nextLegacyRevision(): Long = store.lockRevisionFlow.first() + 1L

    private suspend fun apply(
        state: DesiredLockState,
        authoritative: Boolean,
    ): LockReconcileResult {
        val currentRevision = store.lockRevisionFlow.first()
        val shouldApply =
            if (authoritative) {
                LockRevisionPolicy.shouldApplyAuthoritative(state.revision, currentRevision)
            } else {
                LockRevisionPolicy.shouldApplyFirebase(state.revision, currentRevision)
            }
        if (!shouldApply) {
            return LockReconcileResult(applied = false, locked = false)
        }
        val remaining = LockExpiryPolicy.remainingMillis(state.locked_until)
        val locked = state.locked_until != null && (remaining == null || remaining > 0L)
        if (locked) {
            store.saveLockState(
                until = requireNotNull(state.locked_until),
                imageUrl = state.image_url,
                message = state.message,
                revision = state.revision,
            )
        } else {
            store.clearLockStateAtRevision(state.revision)
        }
        return LockReconcileResult(
            applied = true,
            locked = locked,
            until = state.locked_until,
            message = state.message,
            imageUrl = state.image_url,
        )
    }
}
