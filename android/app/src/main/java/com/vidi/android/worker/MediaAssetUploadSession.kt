package com.vidi.android.worker

import com.vidi.android.data.local.EnrollmentIdentity
import kotlinx.coroutines.CancellationException

/** Returns true only when independent image work needs a later retry. */
internal class MediaAssetUploadSession(
    private val runtime: MediaActivityRuntime,
    private val send: suspend (EnrollmentIdentity, String, NormalizedMediaAsset) -> Int,
) {
    suspend fun upload(): Boolean {
        val identity = runtime.currentEnrollment() ?: return false
        if (runtime.hasPendingUploads()) return true
        var retry = false
        for (hash in runtime.pendingAssets(identity)) {
            if (runtime.hasPendingUploads()) return true
            val asset = runtime.readAsset(identity, hash)
            if (asset == null) {
                runtime.finishAsset(identity, hash, false)
                continue
            }
            if (runtime.currentEnrollment() != identity) return false
            val status = try {
                send(identity, hash, asset)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (_: Exception) {
                retry = true
                continue
            }
            when (status) {
                201, 204 -> runtime.finishAsset(identity, hash, true)
                400, 413, 415, 422 -> runtime.finishAsset(identity, hash, false)
                409 -> {
                    // The captured generation is authoritatively closed.
                    for (pending in runtime.pendingAssets(identity)) {
                        runtime.finishAsset(identity, pending, false)
                    }
                    return false
                }
                else -> retry = true // Includes 425: reference not committed yet.
            }
        }
        return retry
    }
}
