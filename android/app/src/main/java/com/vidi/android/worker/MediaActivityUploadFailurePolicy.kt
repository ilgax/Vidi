package com.vidi.android.worker

internal enum class MediaActivityUploadFailureDecision {
    /** Reduce the request size and schedule another attempt without data loss. */
    SPLIT_AND_RETRY,

    /** Preserve the failing intervals locally but stop retrying them. */
    QUARANTINE_AND_CONTINUE,

    /** Retry with existing WorkManager backoff. */
    RETRY,
}

/**
 * Permanent item-level rejections only ever arrive inside HTTP 200 responses.
 * A batch-level 4xx must never delete valid telemetry and must never quarantine
 * unrelated activities:
 *  - 413 splits the request size and retries;
 *  - 400/422 bisect the batch and per-request interval limit first, so one
 *    problematic item is isolated;
 *  - only at the minimum unit does quarantine apply, and it is scoped to the
 *    failing intervals, never to the package+title merge identity.
 */
internal object MediaActivityUploadFailurePolicy {
    const val QUARANTINE_AFTER_ATTEMPTS = 3

    fun decide(
        statusCode: Int,
        runAttemptCount: Int,
        batchLimit: Int,
        intervalLimit: Int,
    ): MediaActivityUploadFailureDecision = when (statusCode) {
        413 -> if (canSplit(batchLimit, intervalLimit)) {
            MediaActivityUploadFailureDecision.SPLIT_AND_RETRY
        } else {
            MediaActivityUploadFailureDecision.RETRY
        }

        400, 422 -> when {
            canSplit(batchLimit, intervalLimit) ->
                MediaActivityUploadFailureDecision.SPLIT_AND_RETRY

            runAttemptCount >= QUARANTINE_AFTER_ATTEMPTS ->
                MediaActivityUploadFailureDecision.QUARANTINE_AND_CONTINUE

            else -> MediaActivityUploadFailureDecision.RETRY
        }

        else -> MediaActivityUploadFailureDecision.RETRY
    }

    fun canSplit(batchLimit: Int, intervalLimit: Int): Boolean =
        batchLimit > 1 || intervalLimit > 1

    fun halveBatchLimit(value: Int): Int = maxOf(1, value / 2)

    fun halveIntervalLimit(value: Int): Int = maxOf(1, value / 2)
}