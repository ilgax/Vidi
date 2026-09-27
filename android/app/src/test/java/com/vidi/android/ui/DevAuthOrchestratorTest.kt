package com.vidi.android.ui

import com.vidi.android.data.api.DevAuthTransaction
import org.junit.Assert.*
import org.junit.Test

class DevAuthOrchestratorTest {
    private fun transaction(chain: List<String>, index: Int) = DevAuthTransaction(
        "opaque", chain, index, chain.take(index), "2030-01-01T00:00:00Z", "pending",
    )

    @Test fun everyOrderedSubsetUsesServerProgress() {
        var count = 0
        fun visit(chain: List<String>) {
            if (chain.isNotEmpty()) {
                count++
                chain.indices.forEach { index ->
                    assertEquals(chain[index], DevAuthOrchestrator.current(transaction(chain, index))!!.id)
                }
                assertNull(DevAuthOrchestrator.current(transaction(chain, chain.size).copy(status = "completed", session = "opaque-session")))
            }
            DevAuthOrchestrator.factors.keys.filter { it !in chain }.forEach { visit(chain + it) }
        }
        visit(emptyList())
        assertEquals(15, count)
    }

    @Test fun malformedProgressNeverUnlocksOrChoosesFallback() {
        val valid = transaction(listOf("passkey", "ring"), 0)
        listOf(valid.copy(policy_snapshot = emptyList()), valid.copy(current_factor_index = 1),
            valid.copy(status = "completed", session = "fake"), valid.copy(policy_snapshot = listOf("unknown")),
            valid.copy(completed_factors = listOf("ring"))).forEach {
            assertTrue(runCatching { DevAuthOrchestrator.current(it) }.isFailure)
        }
        assertFalse(DevAuthOrchestrator.factors.getValue("passkey").legacy)
        assertEquals(setOf("passkey", "passphrase", "ring"), DevAuthOrchestrator.factors.keys)
        assertTrue(DevAuthOrchestrator.factors.getValue("passphrase").legacy)
        assertTrue(DevAuthOrchestrator.factors.getValue("ring").legacy)
    }
}
