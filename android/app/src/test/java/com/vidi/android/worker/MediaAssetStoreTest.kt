package com.vidi.android.worker

import org.junit.Assert.*
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class MediaAssetStoreTest {
    @get:Rule val temporary = TemporaryFolder()
    private val image = NormalizedMediaAsset(byteArrayOf(1, 2, 3), "image/jpeg")

    @Test fun `hash is stable lowercase SHA256 and storage deduplicates`() {
        assertEquals("039058c6f2c0cb492c533b0a4d14ef77cc0f78abccced5287d84a1a2011cfb81", image.sha256)
        val root = temporary.newFolder()
        val store = MediaAssetStore(root)
        store.activate("generation-a")
        repeat(3) { assertEquals(image.sha256, store.put(image)) }
        assertEquals(1, root.resolve("generation-a").listFiles()!!.size)
        assertTrue(store.pending().isEmpty())
    }

    @Test fun `pending retry survives process restart and success removes bytes`() {
        val root = temporary.newFolder()
        val store = MediaAssetStore(root)
        store.activate("generation-a")
        store.put(image)
        store.eligible(listOf(image.sha256))
        val restarted = MediaAssetStore(root)
        restarted.activate("generation-a")
        assertEquals(listOf(image.sha256), restarted.pending())
        assertArrayEquals(image.bytes, restarted.read(image.sha256)!!.bytes)
        // A failed upload does not call finish and remains independently pending.
        assertEquals(listOf(image.sha256), restarted.pending())
        restarted.finish(image.sha256, true)
        assertTrue(restarted.pending().isEmpty())
        assertNull(restarted.read(image.sha256))
        assertEquals(image.sha256, restarted.put(image))
        assertFalse(root.resolve("generation-a/${image.sha256}").exists())
    }

    @Test fun `unenrollment and a new generation remove old pending assets`() {
        val root = temporary.newFolder()
        val store = MediaAssetStore(root)
        store.activate("generation-a")
        store.put(image)
        store.eligible(listOf(image.sha256))
        store.activate("generation-b")
        assertTrue(store.pending().isEmpty())
        assertFalse(root.resolve("generation-a").exists())
        store.put(image)
        store.clear()
        assertFalse(root.exists())
    }

    @Test fun `invalid and oversized assets and corrupted bytes fail independently`() {
        val root = temporary.newFolder()
        val store = MediaAssetStore(root)
        store.activate("generation-a")
        assertNull(store.put(NormalizedMediaAsset(ByteArray(256 * 1024 + 1), "image/png")))
        assertNull(store.put(NormalizedMediaAsset(byteArrayOf(1), "image/webp")))
        store.put(image)
        root.resolve("generation-a/${image.sha256}").writeBytes(byteArrayOf(9))
        assertNull(store.read(image.sha256))
        store.finish(image.sha256, false)
        assertFalse(root.resolve("generation-a/${image.sha256}").exists())
    }
}
