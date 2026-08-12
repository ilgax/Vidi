package com.vidi.android.worker

import java.util.concurrent.Executors
import org.junit.Assert.assertTrue
import org.junit.Test

class RawDnsFallbackResolverTest {
    @Test
    fun closeShutsDownTheServiceOwnedExecutor() {
        val executor = Executors.newSingleThreadExecutor()
        val resolver = AndroidRawDnsFallbackResolver(executor)

        resolver.close()
        resolver.close()

        assertTrue("fallback executor must be shut down on full stop", executor.isShutdown)
    }
}
