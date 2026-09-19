package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNull
import org.junit.Test

class MediaSessionIdentityIndexTest {
    private class Token(val id: String) {
        override fun equals(other: Any?): Boolean = other is Token && other.id == id

        // Deliberately collide every hash so any hash-based key derivation
        // would conflate distinct sessions.
        override fun hashCode(): Int = 0
    }

    @Test
    fun `distinct tokens with colliding hashes never conflate`() {
        val index = MediaSessionIdentityIndex<Token>()

        val first = index.allocate(Token("a"))
        val second = index.allocate(Token("b"))

        assertNotEquals(first, second)
        assertEquals(first, index.allocate(Token("a")))
        assertEquals(second, index.allocate(Token("b")))
        assertEquals(first, index.keyFor(Token("a")))
        assertEquals(second, index.keyFor(Token("b")))
    }

    @Test
    fun `unknown tokens have no key until allocated`() {
        val index = MediaSessionIdentityIndex<Token>()

        assertNull(index.keyFor(Token("a")))
        val key = index.allocate(Token("a"))
        assertEquals(key, index.keyFor(Token("a")))
    }

    @Test
    fun `released keys are never reused for another identity`() {
        val index = MediaSessionIdentityIndex<Token>()
        val first = index.allocate(Token("a"))

        index.release(first)
        assertNull(index.keyFor(Token("a")))

        val second = index.allocate(Token("b"))
        assertNotEquals(first, second)
    }

    @Test
    fun `clear removes all identities`() {
        val index = MediaSessionIdentityIndex<Token>()
        index.allocate(Token("a"))
        index.allocate(Token("b"))

        index.clear()

        assertNull(index.keyFor(Token("a")))
        assertNull(index.keyFor(Token("b")))
    }
}