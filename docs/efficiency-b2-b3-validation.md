# B2/B3 continuation validation

## R2 correction pass (2026-09-22)

Starting feature head: `b4d4bfe00c369e901cb44af4af34d53ea1379869`; freshly fetched
master: `f8a3ff6a455cad56b01697a76cb35809a642da2b`. No intervening feature commits
were present. Before push, master advanced to `f6e6328d6e91992911e0d7ff8543903690afc9f5`
(PR #56) and was merged intact. The two additive Alembic heads are joined by
no-op merge revision `9a5b2c3d4e60`; production-chain checks must include both.
This pass changes R2-01/02/03 only, preserving the existing server
operation/schema/dispatch contracts. The final pushed SHA and inspected CI run
are recorded in PR #55; older evidence below is historical, not proof for R2.

| Finding | Correction | Runtime regression | Result |
| --- | --- | --- | --- |
| R2-01 | GET recovery no longer ends with fast observation. Four retries and 90-second budget remain bounded, with Retry-After and authoritative expiry respected. Overview retains its explicit prior budget. | Real mounted nested operation consumers: HTTP/malformed failure after ~90 seconds, completion available from 120 seconds, convergence by 240 seconds without events/actions/POSTs; exhaustion, persistent work, expiry, hidden return, authorization, sharing and disposal. | Focused tests pass; final command totals below. |
| R2-02 | Stable actor/version/effective-context/target/family session hint, separate memory invalidation, 24-hour/64-entry bounds, scope fences and lookup before automatic inventory submission. | Actual built App + Core acceptance: lost POST response and first lookup, terminal result before real page.reload, original receipt recovered, no extra scan; canonical/alternate origins and both browsers. Store tests cover scope changes, missing/wrong receipts, malformed/unavailable storage and no-change receipts. | Final browser and command results below. |
| R2-03 | Shared evidence-specific presentation with English/Turkish copy. | Mapping and mounted component fixtures distinguish server clearing, OS acknowledgement, Android reports, degraded DNS, unobserved profile repair and unknown evidence; timestamps/read errors retained. | 34 presentation/component tests pass. |

The initial exact-source mounted reproduction failed both slow-monitor recovery
cases and retry-budget exhaustion; the original shared component failed both
localized server-only clearing cases. The initial Chromium reload reproduction
submitted a different client request ID. Firefox initially stopped at the fixture
notification prompt before reaching the assertion; that failure is not evidence
of the application bug. The first corrected browser run passed all 42 cases.
The expanded token-rotation fixture subsequently exposed its Admin stand-in
accepting only the original test token; the stand-in now explicitly recognizes
only its known synthetic rotated/other-actor credentials. Core still performs
actual operation/socket authentication and authorization. No CSP bypass or
production authentication change was introduced. Further fixture checks use the
real `/account` route (the former `/settings` assertion redirected to Home), and
space navigation/reconnect journeys to respect the unchanged production 10r/s,
burst-20 limiter. A prior unpaced Firefox return received an availability error;
that failed run is not counted as passed validation.

R2 local validation before incorporating the subsequently landed master (final
combined-tree results and exact pushed-head CI are recorded
in PR #55):

| Check | Exact command / result |
| --- | --- |
| Dashboard | `npm run build`: **97 files / 695 tests pass**, worker syntax, `vue-tsc -b`, Vite and built-CSP checks pass. All 63 overview lifecycle/calendar tests are retained. |
| Core | `go test ./...`, `CGO_ENABLED=1 go test -race ./...`, `go vet ./...`: pass. |
| Production-chain operations | `go test -c -race -tags=integration -o <probe> ./internal/api`, then `VIDI_TEST_POSTGRES_URL=<isolated> VIDI_TRANSFER_CORE_PROBE=<probe> python -m pytest tests/test_device_operations_migrated.py -q -s`: **1 pass**, with actual operation/inventory/socket subprocess probes and the complete migration chain. |
| Existing PostgreSQL families | Same broad API/DB selectors documented below, including `WSSubscriptionsPostgres`, `OverviewScreenTimePostgres`, `MediaActivityPostgres`, ownership/transfer and migration families: pass. |
| Admin | `python -m pytest tests/ -q --tb=short`: **530 pass**, four dependency deprecation warnings. `ruff check .`: pass; `mypy app/`: **70 files pass**. |
| Browser | `PATH=/usr/local/go/bin:$PATH VIDI_TEST_PYTHON=/tmp/vidi-v2-venv/bin/python npm run test:csp -- --operations`: final result recorded in PR #55. |

Local versions remain Go 1.26.5, Node 22.23.2/npm 10.9.8, Python 3.12.3;
CI uses the repository-pinned toolchains. No workflow, selector, permission,
concurrency, secret or production policy changes are part of this correction. Deployment and physical
device verification remain unperformed.

### Integrated-base checkpoint

At `acbc4f92416c25079593f36ac129e855c43a26b4`, local `npm run build` passed
**98 files / 709 tests**, plus worker/type/build/CSP checks. Full Core unit,
full race and vet passed again. The production migration-chain operation probe
and broad socket/overview/media/ownership/database selectors passed with Alembic
merge head `9a5b2c3d4e60`, retaining both prior branches. All **48** built-browser
cases passed against that integrated tree, including reload/token rotation and
actor/impersonation/authentication-version rejection in both engines.

A final retention regression distinguishes expired **confirmed** hints (ordinary
refresh-on-open remains allowed) from expired unresolved acceptance (no silent
resubmission on that visit). The focused hint/inventory selection passes **33**
tests. The superseding final pushed SHA, complete build count, and actual CI
checkout/steps/results are recorded in the current R2 section of PR #55. This
checkpoint's results are not represented as a later commit's exact-head run.

The first integrated CI run at `622ac465` exposed the overview migration test's
scalar-only regex for `down_revision`: it misclassified both parents of a valid
Alembic merge as additional heads. The helper now reads Alembic's actual revision
graph, retaining the one-head assertion. A focused regression accepts a merged
graph and rejects an additional unmerged branch. The actual production-chain
overview parity probe remains enabled and unchanged; no selector or schema check
was bypassed. That failed run is superseded, not reported as successful validation.

## Earlier combined-feature evidence


This is local fixture evidence for PR #55, recorded on 2026-09-22. The continuation
started at `816a3db963f9005e9d5fd5ed1faaa14c22cf6e0a`; the freshly fetched base remained
`f8a3ff6a455cad56b01697a76cb35809a642da2b`. Implementation checkpoints are `6ad773f`,
`b98ba41`, `125786e`, `45d73a0`, and `315190a`; this evidence commit includes the final
profile-repair acceptance guard and test refinements. The exact pushed SHA and
subsequent CI run/checkout/selector evidence belong in the PR description. A green
base-controlled `pull_request_target` run alone is not proof of the new selectors.

**Historical checkpoint:** exact-head CI subsequently passed at `b4d4bfe` in
[run 35741891282](https://github.com/ilgax/Vidi/actions/runs/35741891282), as recorded
in PR #55. That run is baseline evidence only for this correction pass.
Deployment and physical Android/iOS verification have not occurred. OS responses
are local fixtures; no physical lock/tunnel behavior is inferred from them.

## Review findings and runtime coverage

| Finding | Implementation / regressions |
| --- | --- |
| R1-01 | Seven source projections, transactional public identity/receipts, compact reads, committed notifications, existing-worker recovery and correlated inventory. `device_operations_postgres_test.go` runs actual handlers, Android result ingestion, encrypted profile evidence, composite status and iOS lock semantics against the production migration chain. `deviceIosApps.test.ts` and the real Core browser workflow cover cached/empty inventory, lost acceptance, revision downloads and compact observation. |
| R1-02 | Bounded initial recovery independent of snapshot/command acceptance; separate read warnings. Mounted `RecoveryPanels.test.ts`, `HomeRecovery.test.ts`, `IncidentBadge` coverage and coordinator tests exercise malformed/transient recovery, exhaustion, hidden startup, auth failure and disposal. Read retries never repeat POSTs. |
| R1-03 | Authenticated server anchor plus monotonic boundary scheduling. Mounted full/compact recovery panels advance cooldown and health freshness without fetching terminal history, including clock jumps, hidden return and disposal. |
| R1-04 | Desired/pending/accepted generations, safe retained-stream intersection, bounded retries and acknowledgement watchdog. Real store tests cover rejected/rate-limited/missing/stale acknowledgements, removals and identity fencing; actual Go socket tests cover atomic validation and negotiated/legacy delivery. |
| R1-05 | Explicit nested browsing scope, shared read-only feed/statistics/health recovery and independent stale markers. Mounted browsing/Home/device/student tests cover visibility and resync without initializer mutations; actual browser checks inspect the device page's descriptor set and leaving for a non-DNS page. |
| R1-06 | Existing CI jobs gain reviewed manual `realtime-operations` scope, full Core race, retained overview/media plus socket selectors, a separately logged real-chain operation probe, and the existing one-worker Chromium/Firefox harness. Actual dispatched-head execution remains to be recorded in PR #55. |

The contract and seven evidence mappings are in [the implementation record](efficiency-b2-b3.md).
The matrix combines new adapter/receipt tests with existing family dispatch,
ownership, enrollment and result tests; it is not a claim that every possible
failure permutation was exercised on each physical platform.

## Commands and environments

Linux amd64; Go 1.26.5, Node 22.23.2/npm 10.9.8, Python 3.12.3, Vitest 4.1.10.
PostgreSQL fixtures use
`timescale/timescaledb:latest-pg16@sha256:75d58b53f3337a6babd3a1cce5e503f2300bdede62dd7d743651deb1a95b6d76`.
The operation probe applies the real Admin Alembic chain then Core's complete
migration chain twice. It also verifies the restricted NanoMDM view/grants; no
hand-built schema is substituted for this migration proof.

| Check | Executed command / evidence |
| --- | --- |
| Dashboard | `npm run build`: 93 files / 632 tests; worker syntax, `vue-tsc -b`, Vite and built CSP checks pass. |
| Core | `go test -race ./...`, `go vet ./...`: pass. |
| Operations / sockets / migration | `go test -c -race -tags=integration -o <probe> ./internal/api`; `VIDI_TEST_POSTGRES_URL=<isolated> VIDI_TRANSFER_CORE_PROBE=<probe> python -m pytest tests/test_device_operations_migrated.py -q -s`: pass, invoking `^TestDeviceOperationsMigratedSchemaProbe$`. |
| Existing PostgreSQL families | API selector includes `Relay`, `ProfileIntegrity`, `IOSDNSPostgres`, `OverviewUsagePostgres`, `OverviewScreenTimePostgres`, `WSSubscriptionsPostgres`, `IncidentsPostgres`, `VPNRecoveryPostgresLifecycle`, `VPNResilienceIncidentsPostgres`, `RemovalEntryPointsUseIncidentLifecyclePostgres`, `AppAccessPostgres`, `MediaActivityPostgres`, `OwnershipGate`, `QueuedWebsocketPayload`, `TeacherDeviceListEnrichesIOS`, `TransferredAccessIncidents`: pass. DB `IOSComplianceMigration`, `NativeRetirementMigration`, `BackgroundWorkMigration` PostgreSQL tests pass. |
| Admin | Full isolated-PostgreSQL `python -m pytest tests/ -q`: 530 pass at the preceding implementation checkpoint; final workflow/deployment/day2/schema/browser-owner selection: 89 pass. `ruff check .`: pass. |
| Browser | `VIDI_TEST_PYTHON=<fixture-python> npm run test:csp -- --operations`: 38 pass, Chromium/Firefox, canonical/alternate origins, actual rendered production Nginx policy, original 34 CSP/login/worker tests retained. Four added workflows use real authenticated Core sockets/operation handlers and correlated inventory results. |

All credentials and records are synthetic. Resources have unique names and
cleanup removes only that test's containers/volumes/artifacts. No runner cache
cleanup, production Docker operation or new browser platform was introduced.

## Measurement method

The committed JSON files contain counts only, without credentials or student data:
[HTTP before](evidence/efficiency-b2-b3/http-before.json),
[HTTP after](evidence/efficiency-b2-b3/http-after.json), and
[socket measurements](evidence/efficiency-b2-b3/realtime.json).

The identical mounted Vue fixture was run in a detached `f8a3ff6` checkout and in
the feature checkout. Its SHA-256 is
`1d0ba5e8012c70ecf9f4423d2aa280682b114abb15618012d13b18eee4f2fdd8`.
Commands: `VIDI_MEASUREMENT_BASELINE=1 VIDI_HTTP_MEASUREMENTS=<before> npx vitest run
src/views/EfficiencyMeasurements.test.ts` on the base, and the same command without
the baseline flag on the feature. It mounts real Home/device components with
deterministic HTTP/socket fixtures, advances server time consistently with fake
timers, and stubs unrelated children/icons. Two Home consumers share one module;
these HTTP results must not be described as cross-tab cache sharing. Request
bytes are serialized response JSON, excluding transport headers/compression.

The independent socket fixture uses actual authenticated Gorilla connections and
PostgreSQL authorization: two teacher workspace tabs, one-device, non-DNS, hidden,
and another teacher. At 10/100/500 devices it replays the same producer-shaped DNS
rows at 10 ms intervals into the retained legacy path and negotiated v2. Workspace
v2 subscriptions include DNS statistics. The baseline here is the retained legacy
delivery path, not a separate old-server process. JSON frame bytes exclude WebSocket
framing/compression. Timer scheduling produces small run-to-run count variation.

The 500-device overflow phase adds 1,000 rows while holding the ownership gate.
It asserts bounded telemetry/state queues, delivery of sticky resync, continued
connection usability, and recovery snapshots in mounted consumer tests. It does
not interpret dropped raw rows as complete totals. Database query tracing records
authentication separately from delivery ownership/privacy queries. The ownership
gate remains held through writes; these results do not claim B6B savings.

## HTTP and rendering results

At 500 devices, for two mounted Home consumers:

| Phase | Before GET / JSON bytes | After GET / JSON bytes | Chart component updates, before → after |
| --- | --- | --- | --- |
| Mount | 12 / 494,426 | 5 / 247,133 | 0 → 2 snapshot replacements |
| 500-event burst | 0 / 0 | 5 / 1,965 | 1,000 → 30 (bounded live flushes plus snapshot replacements) |
| Hidden 60 seconds | 2 / 786 | 0 / 0 | 2 → 0 |
| Visible/reconnect | 0 / 0 | 5 / 247,133 | 2 → 2 |

The added compact burst reads and visible reconciliation are intentional. The old
zero reconnect reads represent a recovery gap, not an optimization to preserve.
At all three fixture sizes, disposal leaves zero timers/listeners, mount GETs
fall from 12 to 5, and the feature starts zero hidden GETs. Live chart/table
flushes are bounded to two/second; explicit snapshot replacements are separate.

For the one-device inventory view, identical at 10/100/500 workspace sizes:

| Phase | Before | After |
| --- | --- | --- |
| Mount | 5 GET, 1 POST, 1,401 bytes | 7 GET, 1 POST, 2,185 bytes |
| Pending 15 seconds | 5 whole-device GET, 2,420 bytes | 3 compact operation GET, 2,052 bytes; zero whole-device GET |
| Hidden 10 seconds | 3 GET, 1,452 bytes | Zero GET |
| Visible completion/download | 2 GET, 609 bytes | 5 GET, 1,564 bytes, including the single committed app revision download and read-only visibility snapshot |
| Disposal | Zero timers/listeners | Zero timers/listeners |

There is one accepted refresh POST throughout each run. New operation metadata
adds mount traffic; savings are not claimed for every phase. A one-time device
snapshot on visibility recovery is distinct from whole-device inventory polling.

## Socket and database results

The companion `realtime.json` contains per-view frame/byte/row counts and measured
peak buffers at all three sizes. Non-DNS and hidden v2 views receive zero raw DNS;
the one-device view receives only its own row. Statistics invalidations coalesce
to one workspace state key rather than filling 16 entries with per-device keys.
The numeric summary is generated below from the final local race run.

Operation history contains 60 newer completed sources while preserving older active
work. Both page limits 20 and 50 use five handler data queries and zero writes,
below the 12-query ceiling. Middleware/ownership/privacy query counts are measured
separately by the actual authenticated public-reference route.

A separate child process accepts inventory while NanoMDM is unavailable and exits
immediately without cleanup. The parent recovers its durable public identity,
simulates NanoMDM accepting the same UUID but losing its response, races two worker
claims, and ingests a durable empty result. Retry eligibility is advanced explicitly
in the fixture; measured convergence is test execution latency, not real retry or
physical-device latency. No second command or generic retry worker is created.

| Devices | Legacy raw frames / bytes | V2 raw frames / bytes | V2 control frames / bytes | Delivery/privacy queries legacy → v2 |
| --- | --- | --- | --- | --- |
| 10 | 10 / 1,641 | 1 / 1,440 | 2 / 222 | 255 → 39 |
| 100 | 100 / 16,492 | 5 / 14,237 | 3 / 333 | 2,550 → 111 |
| 500 | 500 / 82,892 | 23 / 71,519 | 7 / 777 | 12,750 → 412 |

Frame/byte columns describe one workspace tab; query columns describe the entire
six-connection experiment, not one tab. Initial auth/subscription queries were
6 legacy versus 26 v2. The overflow fixture peaked at 128 queued events /
21,504 bytes and 1 state entry, delivered 1 sticky resync per workspace
connection, and did not require a connection restart.

The authenticated public-reference status page measured 10 queries: five handler
reads and five middleware/ownership/privacy queries. The final local crash/lost
response fixture converged in 133.99 ms after recovery dispatch began, with retry
eligibility explicitly advanced. This is not a production latency estimate.
