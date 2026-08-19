package com.vidi.android.worker

/** Returns whether a newly visible block state should create an attempt event. */
internal fun shouldQueueAppBlockAttempt(
    shownPackage: String?,
    shownReason: String?,
    packageName: String,
    reason: String,
): Boolean = shownPackage != packageName || shownReason != reason
