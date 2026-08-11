package com.vidi.android.worker

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.delay
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotSame
import org.junit.Assert.assertNull
import org.junit.Assert.assertSame
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test

/**
 * Regression tests for the VPN tunnel-restart lifecycle. These pin the
 * service-lifetime vs tunnel-lifetime split that prevents RESTART from
 * permanently killing the DNS pipeline (scope cancellation + channel close +
 * stopSelf on the happy restart path).
 */
class VpnLifecycleControllerTest {

    // ── restart never invokes final service stop semantics ────────────────

    @Test
    fun restartDoesNotMarkServiceStopped() {
        val controller = VpnLifecycleController()
        controller.newTunnel()
        controller.restartTunnel()

        assertFalse("restart must keep the service alive", controller.serviceStopped)
    }

    @Test
    fun stopServiceIsTheOnlyPathThatMarksServiceStopped() {
        val controller = VpnLifecycleController()
        controller.newTunnel()
        controller.stopService()

        assertTrue(controller.serviceStopped)
        assertFalse("no tunnel may survive a final stop", controller.isTunnelActive)
    }

    @Test
    fun newTunnelAfterFinalStopIsRejected() {
        val controller = VpnLifecycleController()
        controller.newTunnel()
        controller.stopService()

        try {
            controller.newTunnel()
            fail("creating a tunnel after final stop must fail loudly")
        } catch (e: IllegalArgumentException) {
            // expected
        }
    }

    // ── restart creates usable fresh per-tunnel runtime ────────────────────

    @Test
    fun restartCreatesAFreshRuntimeAndNeverReusesDeadChannel() {
        val controller = VpnLifecycleController()
        val first = controller.newTunnel()
        first.markActive()
        val firstChannel = first.channel

        val second = controller.restartTunnel()
        second.markActive()

        assertNotSame("RESTART must build a new runtime", first, second)
        assertTrue("old tunnel must be inactive after restart", first.isChannelClosedForSend)
        assertFalse("old channel must be closed and never reused", first.channel === second.channel)
        assertNotSame(
            "a closed channel must never be the active queue",
            firstChannel,
            controller.currentRuntime()?.channel,
        )
    }

    @Test
    fun restartCreatesFreshScopeAndCancelsThePreviousOne() {
        val controller = VpnLifecycleController()
        val first = controller.newTunnel()
        val firstScope = first.scope

        val second = controller.restartTunnel()

        assertNotSame("RESTART must replace the coroutine scope", firstScope, second.scope)
        assertTrue("old scope must be cancelled", firstScope.isActive.not())
        assertTrue("new scope must be usable", second.scope.isActive)
    }

    // ── stopping state is reset/recreated correctly ────────────────────────

    @Test
    fun tunnelActiveFlagResetsAcrossRestart() {
        val controller = VpnLifecycleController()
        val first = controller.newTunnel()
        first.markActive()
        assertTrue(controller.isTunnelActive)

        controller.stopTunnel()
        assertFalse("stopping a tunnel must clear the active flag", controller.isTunnelActive)

        val second = controller.newTunnel()
        second.markActive()
        assertTrue("a fresh tunnel must be active again", controller.isTunnelActive)
        assertFalse("fresh tunnel must not be closed", second.isChannelClosedForSend)
    }

    @Test
    fun stopTunnelIsIdempotentAndKeepsServiceAlive() {
        val controller = VpnLifecycleController()
        controller.newTunnel()
        controller.stopTunnel()
        controller.stopTunnel() // second call must be a no-op

        assertFalse(controller.serviceStopped)
        assertNull(controller.currentRuntime())
    }

    // ── repeated restarts work indefinitely ────────────────────────────────

    @Test
    fun repeatedRestartsAlwaysYieldUsableRuntimes() {
        val controller = VpnLifecycleController()
        val seenChannels = mutableListOf<Channel<DnsPacketAction.ForwardDns>>()
        val seenScopes = mutableListOf<CoroutineScope>()

        repeat(5) {
            val runtime = controller.restartTunnel()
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
    }

    @Test
    fun workersAreBoundToTheirTunnelGeneration() {
        val controller = VpnLifecycleController()
        val workerCounts = mutableListOf<Int>()

        repeat(3) {
            val runtime = controller.restartTunnel()
            runtime.markActive()
            repeat(VpnWorkerPolicy.DOH_WORKER_COUNT) {
                runtime.addWorker(runtime.scope.launch { /* worker body */ })
            }
            workerCounts += runtime.workerCount()
        }

        // Every generation has exactly the configured worker pool size; the
        // old generations' workers are cancelled with their scope.
        assertEquals(listOf(VpnWorkerPolicy.DOH_WORKER_COUNT, VpnWorkerPolicy.DOH_WORKER_COUNT, VpnWorkerPolicy.DOH_WORKER_COUNT), workerCounts)
        assertTrue("no duplicate workers may accumulate", workerCounts.sum() == VpnWorkerPolicy.DOH_WORKER_COUNT * 3)
    }

    // ── a real worker can exhaust the channel after restart ────────────────

    @Test
    fun freshChannelConsumesWorkAfterRestart() = runBlocking {
        val controller = VpnLifecycleController()

        val first = controller.newTunnel()
        first.markActive()
        first.channel.trySend(DnsPacketAction.ForwardDns(byteArrayOf(1)))
        controller.stopTunnel()
        assertTrue(first.channel.isClosedForSend)

        val second = controller.restartTunnel()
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
        val runtime = controller.newTunnel()
        runtime.markActive()

        controller.stopService()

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
