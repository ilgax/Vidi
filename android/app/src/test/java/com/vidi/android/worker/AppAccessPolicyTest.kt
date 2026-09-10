package com.vidi.android.worker

import com.vidi.android.data.api.AppAccessState
import com.vidi.android.data.api.AppBlockAppPolicy
import com.vidi.android.data.api.AppBlockPolicy
import org.junit.Assert.*
import org.junit.Test
import java.time.Instant

class AppAccessPolicyTest {
    private val identity = "v1.device.signature"
    private val pkg = "com.video.app"
    private val state = AppAccessState(allowed = true, requests_allowed = true, student_id = "student",
        device_id = "device", server_time = "2026-09-10T10:00:00Z", grant_id = "grant",
        package_name = pkg, expires_at = "2026-09-10T10:30:00Z")

    @Test fun freshGrantAllowsOnlyItsDeviceAndPackage() {
        assertTrue(appAccessValid(state, identity, pkg, 100, 200))
        assertFalse(appAccessValid(state, "v1.another.signature", pkg, 100, 200))
        assertFalse(appAccessValid(state, identity, "com.other.app", 100, 200))
        assertFalse(appAccessValid(state.copy(student_id = ""), identity, pkg, 100, 200))
        assertFalse(appAccessValid(state.copy(grant_id = null), identity, pkg, 100, 200))
    }
    @Test fun expiryAndNetworkTimeConsumeLifetimeWithoutWallClock() {
        val short = state.copy(expires_at = "2026-09-10T10:00:00.200Z")
        assertTrue(appAccessValid(short, identity, pkg, 100, 299))
        assertFalse(appAccessValid(short, identity, pkg, 100, 300))
        assertFalse(appAccessValid(state.copy(expires_at = state.server_time), identity, pkg, 100, 100))
        assertFalse(appAccessValid(state, identity, pkg, 100, 1100)) // stale response
        assertFalse(appAccessValid(state.copy(server_time = "invalid"), identity, pkg, 100, 200))
    }
    @Test fun revocationHardRestrictionAndOfflineFailClosed() {
        assertFalse(appAccessValid(state.copy(allowed = false), identity, pkg, 100, 200))
        assertFalse(appAccessValid(state.copy(requests_allowed = false), identity, pkg, 100, 200))
        assertFalse(appAccessValid(null, identity, pkg, 100, 200))
        assertFalse(appAccessValid(state, identity, pkg, 100, 99)) // monotonic reset
        // A restarted controller has no response or persisted authorization.
        assertFalse(appAccessValid(null, identity, pkg, 0, 200_000))
    }
    @Test fun normalPolicyStillBlocksWithoutAuthorization() {
        val policy = AppBlockPolicy(apps = listOf(AppBlockAppPolicy(package_name = pkg, always_block = true, allow_access_requests = true)))
        val blocked = AppBlockPolicyEngine.evaluate(policy, pkg, TrustedPolicyTime.Available(Instant.parse(state.server_time)))
        assertTrue(blocked.blocked)
        assertFalse(blocked.blocked && !appAccessValid(state, identity, pkg, 100, 200))
        assertTrue(blocked.blocked && !appAccessValid(null, identity, pkg, 100, 200))
        assertTrue(blocked.blocked && !appAccessValid(state.copy(requests_allowed = false), identity, pkg, 100, 200))
        assertFalse(AppBlockPolicyEngine.evaluate(policy, "com.other.app", TrustedPolicyTime.Available(Instant.parse(state.server_time))).blocked)
    }
}
