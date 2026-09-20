package com.vidi.android.worker

/**
 * Collision-safe identity index for live MediaSession tokens.
 *
 * Equality is the only identity signal, so two distinct active session tokens
 * can never be conflated because their hash codes collide. Each allocated key
 * is a monotonically increasing internal id and is reused while the same token
 * remains active.
 */
internal class MediaSessionIdentityIndex<T : Any>(private val prefix: String = "session") {
    private data class Entry<T>(val identity: T, val key: String)

    private val entries = mutableListOf<Entry<T>>()
    private var nextId = 0L

    fun keyFor(identity: T): String? = entries.firstOrNull { it.identity == identity }?.key

    fun allocate(identity: T): String {
        keyFor(identity)?.let { return it }
        val key = "$prefix-${nextId++}"
        entries += Entry(identity, key)
        return key
    }

    fun release(key: String) {
        entries.removeAll { it.key == key }
    }

    fun clear() {
        entries.clear()
    }
}