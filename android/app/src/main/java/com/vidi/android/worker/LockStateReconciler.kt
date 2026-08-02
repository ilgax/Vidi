package com.vidi.android.worker

import com.vidi.android.data.api.DesiredLockState
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.data.local.LockStateUpdateStatus
import com.vidi.android.data.local.StoredLockState
import com.vidi.android.ui.LockExpiryPolicy
import kotlinx.coroutines.flow.first

internal data class LockReconcileResult(
    val status: LockReconcileStatus,
    val applied: Boolean,
    val locked: Boolean,
    val until: String? = null,
    val message: String? = null,
    val imageUrl: String? = null,
)

internal enum class LockReconcileStatus {
    APPLIED,
    STALE,
    UNCHANGED,
}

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
        val remaining = LockExpiryPolicy.remainingMillis(state.locked_until)
        val locked = state.locked_until != null && (remaining == null || remaining > 0L)
        val update = store.applyLockState(
            state = StoredLockState(
                revision = state.revision,
                lockedUntil = if (locked) state.locked_until else null,
                message = if (locked) state.message else null,
                imageUrl = if (locked) state.image_url else null,
            ),
            allowEqualRevision = authoritative,
        )
        // Heartbeat must re-present an equal persisted state after restart even
        // though the DataStore edit correctly reports that no write was needed.
        val effectiveState = if (
            update.status == LockStateUpdateStatus.APPLIED ||
            (authoritative && update.status == LockStateUpdateStatus.UNCHANGED)
        ) {
            update.state
        } else {
            null
        }
        return LockReconcileResult(
            status = when (update.status) {
                LockStateUpdateStatus.APPLIED ->
                    LockReconcileStatus.APPLIED
                LockStateUpdateStatus.STALE ->
                    LockReconcileStatus.STALE
                LockStateUpdateStatus.UNCHANGED ->
                    LockReconcileStatus.UNCHANGED
            },
            applied = effectiveState != null,
            locked = effectiveState?.lockedUntil != null,
            until = effectiveState?.lockedUntil,
            message = effectiveState?.message,
            imageUrl = effectiveState?.imageUrl,
        )
    }
}
