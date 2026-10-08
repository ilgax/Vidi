package com.vidi.android.worker

import java.io.File
import java.security.MessageDigest

internal const val MEDIA_ASSET_MAX_BYTES = 256 * 1024
internal const val MEDIA_ASSET_MAX_FILES = 128
internal val MEDIA_ASSET_HASH = Regex("[0-9a-f]{64}")

internal data class NormalizedMediaAsset(val bytes: ByteArray, val mime: String) {
    val sha256: String = MessageDigest.getInstance("SHA-256").digest(bytes)
        .joinToString("") { "%02x".format(it.toInt() and 0xff) }
}

/** Separate, bounded durable outbox. Only hashes enter the activity snapshot.
 * Atomic byte replacement and eligibility markers survive process death. All
 * access is through the runtime's enrollment lock. Failed images are optional.
 */
internal class MediaAssetStore(private val root: File) {
    private var generation: String? = null
    private val uploaded = mutableSetOf<String>()

    fun activate(value: String) {
        require(value.matches(Regex("[a-zA-Z0-9-]+")))
        if (generation == value) return
        root.mkdirs()
        root.listFiles()?.filter { it.name != value }?.forEach { it.deleteRecursively() }
        generation = value
        uploaded.clear()
        directory().mkdirs()
    }

    private fun directory() = File(root, requireNotNull(generation))

    fun put(asset: NormalizedMediaAsset): String? {
        if (asset.bytes.isEmpty() || asset.bytes.size > MEDIA_ASSET_MAX_BYTES ||
            asset.mime !in setOf("image/jpeg", "image/png")) return null
        val hash = asset.sha256
        if (hash in uploaded) return hash
        val file = File(directory(), hash)
        if (file.exists()) return hash
        pruneExpired()
        // Abandoned images (skipped Shorts, sub-threshold songs) are never
        // marked ready. Evict the oldest of those so they cannot fill the cap
        // and block every new image until they expire.
        val stored = directory().listFiles().orEmpty().filter { MEDIA_ASSET_HASH.matches(it.name) }
        val ready = stored.filter { File(directory(), "${it.name}.ready").exists() }.map { it.name }.toSet()
        val evictable = stored.filter { it.name !in ready }.sortedBy { it.lastModified() }
        val excess = stored.size - (MEDIA_ASSET_MAX_FILES - 1)
        evictable.take(maxOf(0, excess)).forEach { it.delete() }
        if (directory().listFiles().orEmpty().count { MEDIA_ASSET_HASH.matches(it.name) } >= MEDIA_ASSET_MAX_FILES) return null
        val temporary = File(directory(), "$hash.tmp")
        temporary.outputStream().use { it.write(asset.bytes); it.flush() }
        if (!temporary.renameTo(file)) { temporary.delete(); return null }
        return hash
    }

    fun eligible(hashes: Collection<String>) {
        for (hash in hashes.filter { MEDIA_ASSET_HASH.matches(it) }) {
            if (File(directory(), hash).isFile) File(directory(), "$hash.ready").writeText("")
        }
    }

    private fun pruneExpired() {
        directory().listFiles().orEmpty()
            .filter { System.currentTimeMillis() - it.lastModified() > MEDIA_ACTIVITY_LOCAL_RETENTION_MS }
            .forEach { it.delete() }
    }

    fun pending(): List<String> {
        pruneExpired()
        return directory().listFiles().orEmpty()
        .filter { it.name.endsWith(".ready") }
        .map { it.name.removeSuffix(".ready") }
        .filter { MEDIA_ASSET_HASH.matches(it) && File(directory(), it).isFile }
        .sorted()
    }

    fun read(hash: String): NormalizedMediaAsset? {
        if (!MEDIA_ASSET_HASH.matches(hash)) return null
        val file = File(directory(), hash)
        if (!file.isFile || file.length() !in 1..MEDIA_ASSET_MAX_BYTES.toLong()) return null
        val bytes = file.readBytes()
        val mime = if (bytes.size >= 8 && bytes[0] == 0x89.toByte() && bytes[1] == 0x50.toByte()) "image/png" else "image/jpeg"
        return NormalizedMediaAsset(bytes, mime).takeIf { it.sha256 == hash }
    }

    fun finish(hash: String, success: Boolean) {
        if (!MEDIA_ASSET_HASH.matches(hash)) return
        if (success) uploaded += hash
        File(directory(), "$hash.ready").delete()
        File(directory(), hash).delete()
    }

    fun clear() {
        root.deleteRecursively()
        uploaded.clear()
        generation = null
    }
}
