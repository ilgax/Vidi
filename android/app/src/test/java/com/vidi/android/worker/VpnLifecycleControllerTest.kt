package com.vidi.android.worker

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import java.io.FileDescriptor
import java.util.concurrent.atomic.AtomicInteger

/**
 * Fake generation-owned TUN handle. Records close() so tests can prove that
 * tearing down one generation never touches another's resources.
 */
private class FakeTunnelFd : TunnelFd {
    private val descriptor = FileDescriptor()
    @Volatile
    private var closedFlag = false
    val closeCount = AtomicInteger(0)

    override val fileDescriptor: FileDescriptor get() = descriptor
    override val isClosed: Boolean get() = closedFlag

    override fun close() {
        if (closedFlag) return
        closedFlag = true
        closeCount.incrementAndGet()
    }
}

/** Recording writer proving which generation received a write. */
private class RecordingWriter : TunnelWriter {
    val written = mutableListOf<ByteArray>()
    var closed = false

    override fun write(bytes: ByteArray) {
        written += bytes
    }

    override fun close() {
        closed = true
    }
}

/**
 * Regression tests for the VPN tunnel-restart lifecycle. These pin the
 * service-lifetime vs tunnel-lifetime split that prevents RESTART from
 * permanently killing the DNS pipeline (scope cancellation + channel close +
 * stopSelf on the happy restart path), and that ALL TUN I/O is
 * generation-owned: an old reader/writer/fd can never affect a newer
 * generation, and a stale DoH response can never be written into a new
 * tunnel.
 */
class VpnLifecycleControllerTest {

    private fun controllerWithWriters(
        writers: MutableList<RecordingWriter> = mutableListOf(),
    ): VpnLifecycleController = VpnLifecycleController(
        runtimeFactory = { fd ->
            VpnTunnelRuntime(
                fd,
                CoroutineScope(SupervisorJob() + Dispatchers.IO),
                writerSupplier = {
                    RecordingWriter().also(writers::add)
                },
            )
        },
    )

    // ── restart never invokes final service stop semantics ────────────────

    @Test
    fun restartDoesNotMarkServiceStopped() {
        val controller = VpnLifecycleController()
        controller.newTunnel(FakeTunnelFd())
        controller.restartTunnel(FakeTunnelFd())

        assertFalse("restart must keep the service alive", controller.serviceStopped)
    }

    @Test
    fun stopServiceIsTheOnlyPathThatMarksServiceStopped() {
        val controller = VpnLifecycleController()
        controller.newTunnel(FakeTunnelFd())
        controller.stopService()

        assertTrue(controller.serviceStopped)
        assertFalse("no tunnel may survive a final stop", controller.isTunnelActive)
    }

    @Test
    fun newTunnelAfterFinalStopIsRejected() {
        val controller = VpnLifecycleController()
        controller.newTunnel(FakeTunnelFd())
        controller.stopService()

        try {
            controller.newTunnel(FakeTunnelFd())
            fail("creating a tunnel after final stop must fail loudly")
        } catch (e: IllegalArgumentException) {
            // expected
        }
    }

    // ── restart creates usable fresh per-tunnel runtime ────────────────────

    @Test
    fun restartCreatesAFreshRuntimeAndNeverReusesDeadChannel() {
        val controller = VpnLifecycleController()
        val first = controller.newTunnel(FakeTunnelFd())
        first.markActive()
        val firstChannel = first.channel

        val second = controller.restartTunnel(FakeTunnelFd())
        second.markActive()

        assertNotSame("RESTART must build a new runtime", first, second)
        assertTrue("old tunnel must be closed after restart", first.isClosed)
        assertTrue("old channel must be closed and never reused", first.isChannelClosedForSend)
        assertNotSame(
            "a closed channel must never be the active queue",
            firstChannel,
            controller.currentRuntime()?.channel,
        )
    }

    @Test
    fun restartCreatesFreshScopeAndCancelsThePreviousOne() {
        val controller = VpnLifecycleController()
        val first = controller.newTunnel(FakeTunnelFd())
        val firstScope = first.scope

        val second = controller.restartTunnel(FakeTunnelFd())

        assertNotSame("RESTART must replace the coroutine scope", firstScope, second.scope)
        assertTrue("old scope must be cancelled", firstScope.isActive.not())
        assertTrue("new scope must be usable", second.scope.isActive)
    }

    // ── TUN I/O generation isolation ────────────────────────────────────────

    @Test
    fun oldFdCleanupCannotAffectNewGeneration() {
        val controller = VpnLifecycleController()
        val fdA = FakeTunnelFd()
        val fdB = FakeTunnelFd()

        val a = controller.newTunnel(fdA)
        a.markActive()
        controller.stopTunnel() // closes generation A's fd and streams

        assertEquals("stopTunnel must close generation A's fd", 1, fdA.closeCount.get())
        assertFalse("generation B's fd must be unaffected", fdB.isClosed)

        val b = controller.newTunnel(fdB)
        b.markActive()
        assertFalse("new generation must be usable", b.isClosed)
        controller.stopTunnel()
        assertEquals("each generation closes exactly its own fd", 1, fdB.closeCount.get())
    }

    @Test
    fun writerIsGenerationOwnedAndNeverShared() {
        val writers = mutableListOf<RecordingWriter>()
        val controller = controllerWithWriters(writers)

        val a = controller.newTunnel(FakeTunnelFd())
        a.markActive()
        a.write(byteArrayOf(1))
        val writerA = writers.single()

        val b = controller.restartTunnel(FakeTunnelFd())
        b.markActive()
        b.write(byteArrayOf(2))
        val writerB = writers.last()

        assertNotSame("each generation must own its own writer", writerA, writerB)
        assertEquals(2, writers.size) // one writer per generation, never shared
        assertEquals(1, writerA.written.size)
        assertArrayEquals(byteArrayOf(1), writerA.written.single())
        assertEquals(1, writerB.written.size)
        assertArrayEquals(byteArrayOf(2), writerB.written.single())
    }

    @Test
    fun oldWriterCleanupCannotAffectNewGeneration() {
        val writers = mutableListOf<RecordingWriter>()
        val controller = controllerWithWriters(writers)

        val a = controller.newTunnel(FakeTunnelFd())
        a.markActive()
        a.write(byteArrayOf(1)) // materialize generation A's writer
        controller.stopTunnel() // closes generation A's writer

        assertTrue("generation A's writer must be closed", writers[0].closed)

        val b = controller.newTunnel(FakeTunnelFd())
        b.markActive()
        b.write(byteArrayOf(2))
        controller.stopTunnel()

        assertEquals("both generations wrote through their own writers", 2, writers.size)
        assertTrue("generation B's writer must be closed only by its own stop", writers[1].closed)
        assertArrayEquals(byteArrayOf(2), writers[1].written.single())
        // A's writer must never receive B's bytes.
        assertArrayEquals(byteArrayOf(1), writers[0].written.single())
    }

    @Test
    fun staleWriteAfterInactiveIsDropped() {
        val writers = mutableListOf<RecordingWriter>()
        val controller = controllerWithWriters(writers)

        val a = controller.newTunnel(FakeTunnelFd())
        a.markActive()
        controller.stopTunnel() // generation A is now inactive and closed

        // An old worker finishing late must not write to its closed runtime.
        a.write(byteArrayOf(99))

        val b = controller.newTunnel(FakeTunnelFd())
        b.markActive()
        b.write(byteArrayOf(7))

        // No writer was ever materialized for A: the stale write was dropped.
        assertEquals(1, writers.size)
        assertArrayEquals(byteArrayOf(7), writers.single().written.single())
    }

    @Test
    fun outstandingDoHCannotWriteIntoNewTunnel() = runBlocking {
        val writers = mutableListOf<RecordingWriter>()
        val controller = controllerWithWriters(writers)

        val a = controller.newTunnel(FakeTunnelFd())
        a.markActive()

        // The "in-flight DoH call" on A: completes after A is stopped.
        launch {
            delay(50)
            a.write(byteArrayOf(1, 2, 3))
        }

        controller.stopTunnel()

        val b = controller.newTunnel(FakeTunnelFd())
        b.markActive()
        b.write(byteArrayOf(4))

        delay(120) // let the stale write complete its delay

        assertEquals(
            "stale DoH response must never enter the new tunnel",
            1,
            writers.size,
        )
        assertArrayEquals(byteArrayOf(4), writers.single().written.single())
    }

    // ── stopping state is reset/recreated correctly ────────────────────────

    @Test
    fun tunnelActiveFlagResetsAcrossRestart() {
        val controller = VpnLifecycleController()
        val first = controller.newTunnel(FakeTunnelFd())
        first.markActive()
        assertTrue(controller.isTunnelActive)

        controller.stopTunnel()
        assertFalse("stopping a tunnel must clear the active flag", controller.isTunnelActive)

        val second = controller.newTunnel(FakeTunnelFd())
        second.markActive()
        assertTrue("a fresh tunnel must be active again", controller.isTunnelActive)
        assertFalse("fresh tunnel must not be closed", second.isClosed)
    }

    @Test
    fun stopTunnelIsIdempotentAndKeepsServiceAlive() {
        val controller = VpnLifecycleController()
        val fd = FakeTunnelFd()
        controller.newTunnel(fd)
        controller.stopTunnel()
        controller.stopTunnel() // second call must be a no-op

        assertFalse(controller.serviceStopped)
        assertNull(controller.currentRuntime())
        assertEquals("fd must be closed exactly once", 1, fd.closeCount.get())
    }

    // ── repeated restarts work indefinitely ────────────────────────────────

    @Test
    fun repeatedRestartsAlwaysYieldUsableRuntimes() {
        val controller = VpnLifecycleController()
        val seenChannels = mutableListOf<Channel<DnsPacketAction.ForwardDns>>()
        val seenScopes = mutableListOf<CoroutineScope>()
        val fds = mutableListOf<FakeTunnelFd>()

        repeat(5) {
            val fd = FakeTunnelFd()
            fds += fd
            val runtime = controller.restartTunnel(fd)
            runtime.markActive()
            seenChannels += runtime.channel
            seenScopes += runtime.scope
            assertTrue("runtime #$it must accept packets", !runtime.channel.isClosedForSend)
            assertTrue("runtime #$it must be active", runtime.active)
            assertTrue("runtime #$it scope must be usable", runtime.scope.isActive)
        }

        assertEquals(5, seenChannels.distinct().size)
        assertEquals(5, seenScopes.distinct().size)
        // Every previous generation is fully dead: no leaks, no reuse.
        seenChannels.dropLast(1).forEach { assertTrue(it.isClosedForSend) }
        seenScopes.dropLast(1).forEach { assertTrue(it.isActive.not()) }
        // Every previous fd was closed exactly once; the live one stays open.
        fds.dropLast(1).forEach { assertEquals(1, it.closeCount.get()) }
        assertEquals(0, fds.last().closeCount.get())
    }

    @Test
    fun workersAreBoundToTheirTunnelGeneration() {
        val controller = VpnLifecycleController()
        val workerCounts = mutableListOf<Int>()

        repeat(3) {
            val runtime = controller.restartTunnel(FakeTunnelFd())
            runtime.markActive()
            repeat(VpnWorkerPolicy.DOH_WORKER_COUNT) {
                runtime.addWorker(runtime.scope.launch { /* worker body */ })
            }
            workerCounts += runtime.workerCount()
        }

        // Every generation has exactly the configured worker pool size; the
        // old generations' workers are cancelled with their scope.
        assertEquals(
            listOf(VpnWorkerPolicy.DOH_WORKER_COUNT, VpnWorkerPolicy.DOH_WORKER_COUNT, VpnWorkerPolicy.DOH_WORKER_COUNT),
            workerCounts,
        )
        assertTrue("no duplicate workers may accumulate", workerCounts.sum() == VpnWorkerPolicy.DOH_WORKER_COUNT * 3)
    }

    // ── a real worker can exhaust the channel after restart ────────────────

    @Test
    fun freshChannelConsumesWorkAfterRestart() = runBlocking {
        val controller = VpnLifecycleController()

        val first = controller.newTunnel(FakeTunnelFd())
        first.markActive()
        first.channel.trySend(DnsPacketAction.ForwardDns(byteArrayOf(1)))
        controller.stopTunnel()
        assertTrue(first.channel.isClosedForSend)

        val second = controller.restartTunnel(FakeTunnelFd())
        second.markActive()
        val received = mutableListOf<DnsPacketAction.ForwardDns>()
        val consumer = launch(Dispatchers.Default) {
            for (packet in second.channel) {
                received += packet
                if (received.size == 1) break
            }
        }
        second.channel.trySend(DnsPacketAction.ForwardDns(byteArrayOf(2)))
        consumer.join()
        assertEquals(1, received.size)
        assertEquals(2, received[0].packet[0].toInt())
    }

    // ── full STOP still tears everything down ───────────────────────────────

    @Test
    fun stopServiceClosesChannelCancelsScopeAndNullsRuntime() {
        val controller = VpnLifecycleController()
        val runtime = controller.newTunnel(FakeTunnelFd())
        runtime.markActive()

        controller.stopService()

        assertTrue(runtime.isClosed)
        assertTrue(runtime.isChannelClosedForSend)
        assertTrue(runtime.scope.isActive.not())
        assertNull(controller.currentRuntime())
        assertTrue(controller.serviceStopped)
        assertFalse(controller.isTunnelActive)
    }

    // ── stealth exclusions survive/recompute across RESTARTs ───────────────

    @Test
    fun restartRecomputesExclusionsFromCurrentStealthState() {
        // The exclusion set is derived per tunnel from the live stealth
        // configuration; RESTART rebuilds it. Vidi itself must always stay
        // excluded, regardless of the stealth toggles in between restarts.
        data class Generation(val stealthActive: Boolean, val hidden: Set<String>)

        val generations = listOf(
            Generation(stealthActive = false, hidden = emptySet()),
            Generation(stealthActive = true, hidden = setOf("com.instagram.android")),
            Generation(stealthActive = true, hidden = setOf("com.instagram.android", "com.google.android.youtube")),
            Generation(stealthActive = false, hidden = setOf("com.instagram.android")),
        )

        val seen = generations.map { gen ->
            StealthVpnPolicy.builderExclusions(
                stealthActive = gen.stealthActive,
                hiddenPackages = gen.hidden,
                selfPackage = "dev.ilgax.vidi",
            )
        }

        assertEquals(
            listOf(
                setOf("dev.ilgax.vidi"),
                setOf("dev.ilgax.vidi", "com.instagram.android"),
                setOf("dev.ilgax.vidi", "com.instagram.android", "com.google.android.youtube"),
                setOf("dev.ilgax.vidi"),
            ),
            seen,
        )
        seen.forEach { exclusions ->
            assertTrue("Vidi must remain self-excluded on every restart", "dev.ilgax.vidi" in exclusions)
        }
    }
}
