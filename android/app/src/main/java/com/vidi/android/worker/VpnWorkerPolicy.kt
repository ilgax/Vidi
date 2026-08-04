package com.vidi.android.worker

/**
 * Tunables for the Vidi VPN DNS forwarding pipeline. Kept in a pure object so
 * tests can pin the constants without touching VpnService internals.
 *
 * The reader drops the newest query when the queue is full rather than blocking,
 * and the worker pool bounds concurrent DoH round-trips. Both limits make a
 * slow/hung tunnel path degrade into per-query retries instead of stalling the
 * whole resolver, while staying fail-closed: a query that fails never resolves.
 */
internal object VpnWorkerPolicy {
    /** Concurrent DoH requests at any moment. */
    const val DOH_WORKER_COUNT = 6

    /** Max queued DNS queries awaiting a worker. Full = drop newest, not block. */
    const val DOH_QUEUE_CAPACITY = 64

    /** Max bytes a single TUN read accepts (IPv4 max packet). */
    const val READ_BUFFER_SIZE = 32767
}
