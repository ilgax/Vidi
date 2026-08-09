package com.vidi.android.security

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PlayIntegrityClientTest {
    @Test
    fun cloudProjectNumberAcceptsOnlyPositiveDecimalLong() {
        assertNull(parsePlayIntegrityCloudProjectNumber(""))
        assertNull(parsePlayIntegrityCloudProjectNumber("abc"))
        assertNull(parsePlayIntegrityCloudProjectNumber("123abc"))
        assertNull(parsePlayIntegrityCloudProjectNumber("0"))
        assertNull(parsePlayIntegrityCloudProjectNumber("-1"))
        assertEquals(123456789L, parsePlayIntegrityCloudProjectNumber("123456789"))
    }
}
