package com.vidi.android.worker

import com.vidi.android.data.local.EnrollmentIdentity

internal data class PreparedMediaActivityUpload(
    val enrollment: EnrollmentIdentity,
    val chunks: List<MediaActivityUploadChunk>,
)

/**
 * Binds an upload batch to the exact enrollment that produced it.
 *
 * [prepare] captures the enrollment and selects only outbox data stamped with
 * its generation. [confirm] re-reads the enrollment immediately before sending
 * and aborts when it changed, so a worker that survived authoritative
 * unenrollment can never authenticate its captured batch under a later
 * enrollment, even when a reactivated device row reuses the same signed token
 * payload.
 */
internal class MediaActivityUploadSession(
    private val runtime: MediaActivityRuntime,
) {
    suspend fun prepare(batchLimit: Int, intervalLimit: Int): PreparedMediaActivityUpload? {
        val enrollment = runtime.currentEnrollment() ?: return null
        val pending = runtime.pendingUploads(batchLimit)
        if (pending.isEmpty()) return null
        val chunks = MediaActivityPayloadPolicy.fit(pending, batchLimit, intervalLimit)
        if (chunks.isEmpty()) return null
        return PreparedMediaActivityUpload(enrollment, chunks)
    }

    suspend fun confirm(prepared: PreparedMediaActivityUpload): PreparedMediaActivityUpload? {
        val current = runtime.currentEnrollment() ?: return null
        return prepared.takeIf {
            it.enrollment.generation == current.generation &&
                it.enrollment.token == current.token
        }
    }
}