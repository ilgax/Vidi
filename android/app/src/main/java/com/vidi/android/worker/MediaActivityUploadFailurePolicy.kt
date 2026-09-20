package com.vidi.android.worker

internal enum class MediaActivityUploadFailureDecision {
    /** Reduce the request size and schedule another attempt without data loss. */
    SPLIT_AND_RETRY,

    /** Preserve the batch locally but stop retrying it so later data flows. */
    QUARANTINE_AND_CONTINUE,

    /** Retry with existing WorkManager backoff. */
    RETRY,
}

/**
 * Permanent item-level rejections only ever arrive inside HTTP 200 responses.
 * A batch-level 4xx must never delete valid telemetry: size mismatches split
 * the request, and repeated unexplained validation failures quarantine the
 * batch locally instead of destroying it.
 */
internal object MediaActivityUploadFailurePolicy {
    const val QUARANTINE_AFTER_ATTEMPTS = 5

    fun decide(
        statusCode: Int,
        runAttemptCount: Int,
        batchLimit: Int,
        intervalLimit: Int,
    ): MediaActivityUploadFailureDecision = when (statusCode) {
        413 -> if (batchLimit > 1 || intervalLimit > 1) {
            MediaActivityUploadFailureDecision.SPLIT_AND_RETRY
        } else {
            MediaActivityUploadFailureDecision.RETRY
        }

        400, 422 -> if (runAttemptCount >= QUARANTINE_AFTER_ATTEMPTS) {
            MediaActivityUploadFailureDecision.QUARANTINE_AND_CONTINUE
        } else {
            MediaActivityUploadFailureDecision.RETRY
        }

        else -> MediaActivityUploadFailureDecision.RETRY
    }

    fun halveBatchLimit(value: Int): Int = maxOf(1, value / 2)

    fun halveIntervalLimit(value: Int): Int = maxOf(1, value / 2)
}