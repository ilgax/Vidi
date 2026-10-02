package com.vidi.android.worker

/**
 * Monotonic clock source. Production uses SystemClock.elapsedRealtime();
 * tests inject a fake. Circuit rules (the 15-second failure window) must
 * NEVER depend on wall-clock time, which can jump.
 */
internal fun interface MonotonicClock {
    fun elapsedMillis(): Long
}

/**
 * Thread-safe DNS circuit breaker for monitored DNS fail-open.
 *
 * States:
 *
 *  MONITORED  — every user DNS query goes to Vidi DoH; failures accumulate
 *               per the opening rule below. Fail-closed (SERVFAIL) before
 *               the circuit opens.
 *
 *  DEGRADED   — user DNS goes straight to the Android underlying-network
 *               resolver (no Vidi attempt, no per-query timeout). A single
 *               service-lifetime probe loop re-probes Vidi every 30s.
 *
 *  RECOVERING — one successful probe has been observed; a single real user
 *               query may confirm recovery immediately. If the device is
 *               idle, the next successful background probe automatically
 *               returns the circuit to MONITORED.
 *
 * Opening rule (BOTH required):
 *   - at least [OPEN_FAILURE_COUNT] consecutive eligible failures
 *   - now - firstEligibleFailureElapsed >= [OPEN_FAILURE_WINDOW_MS]
 *
 * Rules enforced here:
 *   - success (valid DNS response incl. NXDOMAIN) resets the sequence
 *   - FailClosed (non-408 4xx, missing identity) resets the sequence and
 *     never opens; if already DEGRADED/RECOVERING it disables fallback
 *     immediately (revocation must not be bypassed by temporary degraded
 *     mode)
 *   - 429 NEVER opens the circuit
 *   - with [requireOpenConfirmation], meeting the rule only requests an
 *     Internet reachability check; an unreachable Internet discards the
 *     sequence instead of degrading
 *   - eligible failures only count while the device has a validated,
 *     non-VPN (physical) Internet connection; unvalidated connectivity
 *     (offline, captive portal, VPN-only) resets the sequence instead of
 *     degrading DNS protection
 *   - cancellationException never counts (handled by callers; not fed here)
 *   - probe successes: 1 -> RECOVERING, next successful idle probe ->
 *     MONITORED
 *   - probe eligible failure resets recovery successes, remains DEGRADED
 *   - network changes only re-arm probing; they never directly mark Vidi
 *     healthy
 *   - losing validated Internet never forces a DEGRADED circuit back to
 *     MONITORED; restoring it re-arms a probe immediately
 */
internal class DnsCircuitBreaker(
    private val clock: MonotonicClock,
    /**
     * When true, meeting the opening rule does not open the circuit by
     * itself: the caller must claim the pending confirmation
     * ([claimOpenConfirmation]), check that the underlying network really
     * reaches the Internet, and report it via [onOpenConfirmation]. Android's
     * VALIDATED flag is only re-evaluated occasionally, so a Wi-Fi network
     * whose uplink died (or another validated network such as background
     * cellular) can otherwise make a plain connectivity outage look like a
     * Vidi DoH outage. Defaults to false for unit tests and legacy callers.
     */
    private val requireOpenConfirmation: Boolean = false,
    /**
     * Whether Android currently has a validated, non-VPN (physical) Internet
     * connection. Defaults to true for unit tests and legacy call sites; the
     * VPN service injects the real ConnectivityManager-backed check.
     */
    private val validatedInternetAvailable: () -> Boolean = { true },
) {
    enum class State {
        MONITORED,
        DEGRADED,
        RECOVERING,
    }

    @Volatile
    var state: State = State.MONITORED
        private set

    @Volatile
    private var consecutiveEligibleFailures = 0

    @Volatile
    private var recoverySuccesses = 0

    /** True while a recovery trial (real user query) is in flight. */
    @Volatile
    private var recoveryTrialInFlight = false

    /** Coarse reason of the failure that opened the circuit (no domains). */
    @Volatile
    var lastEligibleReason: FailOpenEligibleReason? = null
        private set

    @Volatile
    var degradedSinceElapsed: Long = 0L
        private set

    /**
     * Coarse, operational snapshot for the heartbeat path. Duration is
     * computed from the same monotonic clock that starts the episode; no DNS
     * query data is included.
     */
    data class Diagnostics(
        val state: State,
        val lastEligibleReason: FailOpenEligibleReason?,
        val degradedDurationMs: Long?,
    )

    /** Monotonic time of the last probe schedule reset (probe cadence). */
    @Volatile
    private var lastProbeElapsed = 0L

    /** Monotonic time of the active network candidate change or probe re-arm. */
    @Volatile
    private var lastNetworkChangeElapsed = 0L

    /** Monotonic time of the first eligible failure in the current sequence. */
    @Volatile
    private var firstEligibleFailureElapsed = 0L

    /** Opening rule met; waiting for an Internet reachability confirmation. */
    @Volatile
    private var openConfirmationPending = false

    /** Whether the pending confirmation has been handed to a checker. */
    @Volatile
    private var openConfirmationClaimed = false

    /** Distinguishes confirmations of different failure sequences. */
    @Volatile
    private var openConfirmationGeneration = 0L

    /** Aggregate diagnostics: number of fallback queries (no domains). */
    private val fallbackQueryCount = java.util.concurrent.atomic.AtomicLong(0)

    /** At most one last-resort transport reset is allowed per episode. */
    private var lastResortTransportRecoveryAttempted = false

    fun fallbackQueryCount(): Long = fallbackQueryCount.get()

    companion object {
        const val OPEN_FAILURE_COUNT = 5
        const val OPEN_FAILURE_WINDOW_MS = 15_000L
        const val PROBE_INTERVAL_MS = 30_000L
        const val RECOVERY_PROBE_SUCCESSES_REQUIRED = 1
        const val LAST_RESORT_TRANSPORT_RECOVERY_MS = 10 * 60 * 1_000L
    }

    private val lock = Object()

    // ── User query outcomes (MONITORED + RECOVERING trial) ─────────────────

    /**
     * Feed the outcome of a Vidi DoH call made for a real user DNS query in
     * MONITORED state, or for the single RECOVERING trial.
     * Returns the state the caller should serve the query with:
     * null means "use the Vidi response / SERVFAIL normally".
     */
    fun onUserVidiOutcome(outcome: DohCallOutcome): State {
        val current = synchronized(lock) {
            when (outcome) {
                is DohCallOutcome.Success -> {
                    resetFailureSequenceLocked()
                    if (state == State.RECOVERING) {
                        // The recovery trial succeeded: normal monitored DNS
                        // is confirmed with real user activity.
                        transitionLocked(State.MONITORED)
                        recoverySuccesses = 0
                        recoveryTrialInFlight = false
                    }
                }
                is DohCallOutcome.EligibleInfrastructure -> {
                    if (state == State.DEGRADED) {
                        // Outstanding Vidi calls that failed while degraded do
                        // not open anything; fallback already serves the user.
                        return@synchronized state
                    }
                    recordEligibleFailureLocked(outcome.reason)
                    if (state == State.RECOVERING) {
                        // The recovery trial failed with infrastructure
                        // trouble: back to DEGRADED, drop recovery count.
                        recoverySuccesses = 0
                        recoveryTrialInFlight = false
                        transitionLocked(State.DEGRADED)
                        return@synchronized state
                    }
                }
                is DohCallOutcome.FailClosed -> {
                    // Permanent/security 4xx or missing identity: reset the
                    // sequence. If we were degraded/recovering, disable
                    // fallback immediately — a revoked/removed device must
                    // not keep resolving unfiltered DNS.
                    resetFailureSequenceLocked()
                    recoverySuccesses = 0
                    recoveryTrialInFlight = false
                    if (state != State.MONITORED) {
                        transitionLocked(State.MONITORED)
                    }
                }
            }
            state
        }
        return current
    }

    // ── Open confirmation ───────────────────────────────────────────────────

    /**
     * Claims the pending open confirmation, if any. Returns a token the
     * caller passes back to [onOpenConfirmation] once it knows whether the
     * underlying network reaches the Internet, or null when there is nothing
     * to confirm or another caller already claimed it.
     */
    fun claimOpenConfirmation(): Long? {
        synchronized(lock) {
            if (!openConfirmationPending || openConfirmationClaimed) return null
            if (state != State.MONITORED) return null
            openConfirmationClaimed = true
            return openConfirmationGeneration
        }
    }

    /**
     * Result of the Internet reachability check for a claimed confirmation.
     * Reachable: Vidi DoH is failing while the Internet works, so open the
     * circuit. Unreachable: the network itself is down, which says nothing
     * about Vidi; discard the failure sequence and stay MONITORED. Stale
     * tokens (the sequence was reset meanwhile) are ignored.
     */
    fun onOpenConfirmation(token: Long, internetReachable: Boolean): State {
        synchronized(lock) {
            if (!openConfirmationPending || token != openConfirmationGeneration) return state
            if (state != State.MONITORED) {
                clearOpenConfirmationLocked()
                return state
            }
            if (internetReachable) {
                clearOpenConfirmationLocked()
                transitionLocked(State.DEGRADED)
            } else {
                resetFailureSequenceLocked()
            }
            return state
        }
    }

    // ── DEGRADED behavior ───────────────────────────────────────────────────

    /** Routing decision for one user DNS query, decided atomically. */
    enum class Route {
        /** MONITORED: call Vidi normally. */
        USE_VIDI,

        /** DEGRADED (or RECOVERING while the trial is claimed): fallback. */
        USE_FALLBACK,

        /** RECOVERING: this query is the single recovery trial -> Vidi. */
        CLAIM_RECOVERY_TRIAL,
    }

    /**
     * Atomically decides how to route one user DNS query. Exactly one query
     * in RECOVERING may claim the trial; every other query in RECOVERING
     * (and everything in DEGRADED) uses fallback. No check-then-act race:
     * the claim is part of the same critical section as the state read.
     */
    fun route(): Route {
        synchronized(lock) {
            return when (state) {
                State.MONITORED -> Route.USE_VIDI
                State.DEGRADED -> Route.USE_FALLBACK
                State.RECOVERING -> {
                    if (recoveryTrialInFlight) {
                        Route.USE_FALLBACK
                    } else {
                        recoveryTrialInFlight = true
                        Route.CLAIM_RECOVERY_TRIAL
                    }
                }
            }
        }
    }

    /** True while the circuit is DEGRADED (emergency fallback active). */
    fun shouldUseFallback(): Boolean = state == State.DEGRADED

    /**
     * Whether this query may become the single recovery trial. Exactly one
     * claim succeeds; other concurrent queries keep using fallback.
     */
    fun tryClaimRecoveryTrial(): Boolean {
        return synchronized(lock) {
            if (state != State.RECOVERING || recoveryTrialInFlight) {
                return@synchronized false
            }
            recoveryTrialInFlight = true
            true
        }
    }

    fun cancelRecoveryTrial() {
        synchronized(lock) {
            recoveryTrialInFlight = false
        }
    }

    fun recordFallbackQuery() {
        fallbackQueryCount.incrementAndGet()
    }

    // ── Probes ──────────────────────────────────────────────────────────────

    /**
     * Feed a background probe outcome while DEGRADED/RECOVERING. One
     * successful probe moves DEGRADED -> RECOVERING. If no real
     * recovery trial is in flight, the next successful background probe
     * completes recovery automatically. Eligible probe failures return to or
     * remain DEGRADED; a FailClosed probe disables fallback immediately.
     */
    fun onProbeOutcome(outcome: DohCallOutcome): State {
        synchronized(lock) {
            if (state == State.MONITORED) return state
            when (outcome) {
                is DohCallOutcome.Success -> {
                    if (state == State.RECOVERING) {
                        // Do not race a real user recovery trial. If the
                        // device is idle, however, a further successful probe
                        // is sufficient evidence that Vidi is reachable again
                        // and recovery must not remain stuck waiting for user
                        // DNS activity.
                        if (!recoveryTrialInFlight) {
                            resetFailureSequenceLocked()
                            recoverySuccesses = 0
                            transitionLocked(State.MONITORED)
                        }
                    } else {
                        recoverySuccesses++
                        if (recoverySuccesses >= RECOVERY_PROBE_SUCCESSES_REQUIRED) {
                            recoverySuccesses = 0
                            transitionLocked(State.RECOVERING)
                        }
                    }
                }
                is DohCallOutcome.EligibleInfrastructure -> {
                    recoverySuccesses = 0
                    lastEligibleReason = outcome.reason
                    if (state == State.RECOVERING) {
                        // The probe found Vidi still down while a recovery
                        // trial was pending: drop the trial claim and return
                        // to DEGRADED so the device keeps fallback until two
                        // consecutive probes succeed again.
                        recoveryTrialInFlight = false
                        transitionLocked(State.DEGRADED)
                    }
                }
                is DohCallOutcome.FailClosed -> {
                    // Permanent rejection: leave degraded mode and fail
                    // closed. The heartbeat/404 flow handles removal.
                    recoverySuccesses = 0
                    recoveryTrialInFlight = false
                    transitionLocked(State.MONITORED)
                }
            }
            return state
        }
    }

    fun shouldProbeNow(nowElapsed: Long): Boolean {
        synchronized(lock) {
            if (state == State.MONITORED) return false
            return nowElapsed - lastProbeElapsed >= PROBE_INTERVAL_MS
        }
    }

    /** Records that a probe was performed so the 30s cadence is enforced. */
    fun markProbePerformed(nowElapsed: Long) {
        synchronized(lock) {
            lastProbeElapsed = nowElapsed
        }
    }

    /**
     * Claims the one last-resort transport reset for the current continuous
     * degraded/recovering episode. The caller must immediately re-probe after
     * performing the reset; resetting transport never changes [state].
     */
    fun claimLastResortTransportRecovery(nowElapsed: Long): Boolean {
        synchronized(lock) {
            if (state == State.MONITORED || lastResortTransportRecoveryAttempted) {
                return false
            }
            val episodeDuration = nowElapsed - degradedSinceElapsed
            if (episodeDuration < LAST_RESORT_TRANSPORT_RECOVERY_MS) {
                return false
            }
            lastResortTransportRecoveryAttempted = true
            return true
        }
    }

    /** Returns coarse, operational DNS protection diagnostics atomically. */
    fun diagnostics(nowElapsed: Long = clock.elapsedMillis()): Diagnostics {
        synchronized(lock) {
            if (state == State.MONITORED) {
                return Diagnostics(
                    state = state,
                    lastEligibleReason = null,
                    degradedDurationMs = null,
                )
            }
            return Diagnostics(
                state = state,
                lastEligibleReason = lastEligibleReason,
                degradedDurationMs = (nowElapsed - degradedSinceElapsed).coerceAtLeast(0L),
            )
        }
    }

    // ── Lifecycle / network ─────────────────────────────────────────────────

    /** Network change: re-arm probing. NEVER marks Vidi healthy directly. */
    fun onNetworkChange() {
        synchronized(lock) {
            if (state != State.MONITORED) {
                // Reset the probe schedule so a probe runs promptly on the
                // new network, then settles back to the 30s cadence.
                lastProbeElapsed = clock.elapsedMillis() - PROBE_INTERVAL_MS
            }
        }
    }

    /**
     * Validated physical Internet disappeared. Any partial failure sequence
     * was measured under different connectivity and must not combine with
     * failures after connectivity returns. The circuit state itself is
     * preserved: a DEGRADED circuit stays DEGRADED until probes confirm Vidi
     * is reachable again.
     */
    fun onValidatedInternetLost() {
        synchronized(lock) {
            resetFailureSequenceLocked()
            recoverySuccesses = 0
        }
    }

    /**
     * Validated physical Internet returned. Re-arm probing immediately when
     * the circuit is not MONITORED; this never marks Vidi healthy on its own.
     */
    fun onValidatedInternetRestored() {
        synchronized(lock) {
            if (state != State.MONITORED) {
                lastProbeElapsed = clock.elapsedMillis() - PROBE_INTERVAL_MS
            }
        }
    }

    /** Full service/process restart: begin believing Vidi is reachable. */
    fun resetToMonitored() {
        synchronized(lock) {
            transitionLocked(State.MONITORED)
            resetFailureSequenceLocked()
            recoverySuccesses = 0
            recoveryTrialInFlight = false
            lastEligibleReason = null
            degradedSinceElapsed = 0L
            lastResortTransportRecoveryAttempted = false
        }
    }

    fun currentState(): State = state

    private fun recordEligibleFailureLocked(reason: FailOpenEligibleReason) {
        if (!validatedInternetAvailable()) {
            // Offline/unvalidated/captive-portal/VPN-only connectivity can
            // produce DoH failures that say nothing about Vidi DoH health.
            // Never let them accumulate toward degradation.
            resetFailureSequenceLocked()
            return
        }
        val now = clock.elapsedMillis()
        // Use the sequence count rather than a zero timestamp as the
        // uninitialized marker: a valid monotonic test clock may start at 0.
        if (consecutiveEligibleFailures == 0) {
            firstEligibleFailureElapsed = now
        }
        consecutiveEligibleFailures++
        lastEligibleReason = reason

        val windowMet = now - firstEligibleFailureElapsed >= OPEN_FAILURE_WINDOW_MS
        if (state == State.MONITORED &&
            consecutiveEligibleFailures >= OPEN_FAILURE_COUNT &&
            windowMet
        ) {
            if (requireOpenConfirmation) {
                // Keep failing closed until the caller confirms the Internet
                // is reachable; further failures do not request another check.
                if (!openConfirmationPending) openConfirmationPending = true
            } else {
                transitionLocked(State.DEGRADED)
            }
        }
        // In RECOVERING, a failure already transitions back to DEGRADED
        // above; this function is only called for MONITORED/DEGRADED paths.
    }

    private fun resetFailureSequenceLocked() {
        consecutiveEligibleFailures = 0
        firstEligibleFailureElapsed = 0L
        clearOpenConfirmationLocked()
    }

    private fun clearOpenConfirmationLocked() {
        if (openConfirmationPending || openConfirmationClaimed) {
            openConfirmationGeneration++
        }
        openConfirmationPending = false
        openConfirmationClaimed = false
    }

    private fun transitionLocked(next: State) {
        val previous = state
        if (previous == next) return
        state = next
        if (next == State.DEGRADED) {
            val transitionElapsed = clock.elapsedMillis()
            if (previous == State.MONITORED) {
                // A RECOVERING failure is still the same continuous degraded
                // episode. Preserve its start so the ten-minute last resort
                // cannot be postponed by intermittent recovery probes.
                degradedSinceElapsed = transitionElapsed
                lastResortTransportRecoveryAttempted = false
            }
            // Fire the first probe promptly: mark the previous probe as
            // overdue so shouldProbeNow() is immediately true; the loop then
            // settles into the 30s cadence via markProbePerformed().
            lastProbeElapsed = transitionElapsed - PROBE_INTERVAL_MS
        } else if (next == State.MONITORED) {
            degradedSinceElapsed = 0L
            lastResortTransportRecoveryAttempted = false
        }
        onTransition(previous, next)
    }

    /** Invoked on every state transition (intended for state-flow updates). */
    var onTransition: (State, State) -> Unit = { _, _ -> }
}
