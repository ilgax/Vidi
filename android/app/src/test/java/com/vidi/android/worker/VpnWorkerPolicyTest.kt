package com.vidi.android.worker

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class VpnWorkerPolicyTest {

    @Test
    fun dohWorkerCountIsAtLeastTwo() {
        assertTrue("worker pool must allow concurrent DoH round-trips", VpnWorkerPolicy.DOH_WORKER_COUNT >= 2)
    }

    @Test
    fun queueCapacityIsBoundedButGenerous() {
        assertTrue(VpnWorkerPolicy.DOH_QUEUE_CAPACITY in 16..512)
    }

    @Test
    fun readerBufferFitsMaximumIpv4Packet() {
        assertEquals(32767, VpnWorkerPolicy.READ_BUFFER_SIZE)
    }
}
