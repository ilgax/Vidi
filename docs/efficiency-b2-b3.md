# Efficiency B2 + B3 implementation record

Starting upstream: `f8a3ff6a455cad56b01697a76cb35809a642da2b`, fetched 2026-09-22.
Branch: `feat/efficiency-b2-b3-realtime-operations`. This document distinguishes
implemented contracts from outstanding gates; it is not deployment approval.

## Source inventory at the starting commit

| Producer / event | Audience and resource | Durable read / action | Consumers and recovery |
| --- | --- | --- | --- |
| `dns_log.go`: `dns_log`, `browsing_activity` | Owning teacher; device | DNS log and analytics reads; DNS ingestion | Home, student and device feeds; buffered tables, Home snapshot interval |
| `screen_time.go`: `screen_time_result` | Owning teacher; device | Screen-time requests, entries, snapshots; device/overview collection POST | Overview aggregate and device screen time; bounded observation |
| `protection_health.go`: `device_health` | Owning teacher; device | Device reported protection health | Device page, VPN/DNS panels |
| `user_switch.go`: `android_user_switch` | Owning teacher; device | User-switch history and summary | Home/device summaries |
| `incident_delivery.go`: `incident_updated` | Selected teacher/dev/both audience, including affected students | Incidents and count reads; incident actions | App badge, Home, incident list/drawer/summary, compliance panel |
| `student_transfer.go`: `student_transferred` | Previous and new teacher; identifiers only | Durable transfer receipt, current ownership | App ownership invalidation; no student payload permitted |
| Core `/internal/broadcast` | Internal-authenticated recipient; delivery authorization still required | No durable source of its own | Compatibility publication entrypoint |
| Admin `routers/ws.py`, `core/ws_manager.py` | Duplicate browser socket | No publisher imports/callers outside the router found | Production and day2 gateways already select Core |

`alert` and `alert_resolved` remain legacy listeners in Home/student/device views;
no active producer was found in the scoped Core/Admin source search. The separate
Operations manager/executor product is not a device-operation dispatcher.

## Domain operation inventory (existing execution remains authoritative)

| Family | Source / acceptance | Dispatch and ingestion | Lifetime / evidence |
| --- | --- | --- | --- |
| Android screen time | `screen_time_requests`, entries; device and overview POST | Authenticated check-in/heartbeat pending reconciliation; screen-time result ingestion | Ten-minute domain TTL, existing cleanup; only committed snapshot verifies collection |
| Android VPN recovery | `vpn_recovery_requests`; teacher POST | Authenticated pending reconciliation and recovery report | Existing expiry/cooldown and bounded history; received, attempted, active tunnel differ |
| DNS retry | `dns_retry_requests`; teacher POST | Authenticated pending reconciliation and report | Existing expiry/cooldown; `still_degraded` is a completed unsuccessful check |
| iOS full inventory | `mdm_commands`, installed apps; apps refresh POST | NanoMDM enqueue and command callback | Must correlate full-list purpose and committed receipt, not timestamp alone |
| iOS status | ProfileList and conditionally DeviceInformation command rows | Existing NanoMDM enqueue/callback | Composite partial progress; retain stale-pending refresh behavior |
| iOS profile repair | Desired profile hashes, repair jobs, command rows | Existing repair reconciler; Relay encrypted same-UUID delivery where applicable | Desired revision/enrollment binding and observed profile evidence |
| Android/iOS lock | Revisioned desired state and platform command/evidence | Existing policy reconciliation / NanoMDM | Android persists until newer authenticated Unlock or authoritative unenrollment; iOS timed semantics remain |

## Required implementation gates

A: negotiated subscriptions, bounded queues/batches and delivery authorization.
B: shared read coordinator, consumer migration and bounded DNS rendering.
C: durable public operation identities/receipts/adapters, compact reads and recovery.
D: inventory correlation/UI adoption and Python browser socket retirement.
E: runtime/privacy/PostgreSQL/browser tests, fixture measurements, PR evidence.

These gates are outstanding until supported by the implementation and recorded
commands below. No production or physical-device validation has been performed.

## Implemented real-time contract

Auth remains the first frame at `/api/ws`. `protocol_version: 2` negotiates v2;
`auth_ok.protocol_version` confirms it. Omission selects the existing individual
legacy messages. Explicit other values (including null) are rejected. Credentials
remain in the auth frame. New dashboards accept legacy `auth_ok` and reconcile
without waiting for subscription acknowledgements. Legacy mode still receives
unscoped raw feeds and has no claimed bandwidth savings.

Example replacement (the entire set, including an empty set to unsubscribe):

```json
{"type":"subscriptions_set","generation":1,"subscriptions":[{"topic":"dns_log","scope":{"device":"dvc_00000000000000000000000000000000"}}]}
```

Implemented topic allowlist: `dns_log`, `dns_statistics`, `screen_time_result`,
`device_health`, `android_user_switch`, `browsing_activity`, and reserved
`operation_updated` (its durable producer is still an outstanding B3 gate).
Each descriptor selects exactly one of `authorized:true`, `device`, or `student`.
Teachers and impersonated views submit public device references; real developers
may also submit canonical IDs. Student scopes resolve against current ownership
at delivery. Identical descriptors are deduplicated; generations are positive
JavaScript-safe integers. Stale generations cannot overwrite newer ones; equal
generations are idempotent only for the same set. Rejections preserve the prior
set and disclose no resource-existence details.

Limits: 32 descriptors; 16 KiB incoming frames; 5 replacements/second, burst 10;
128 optional telemetry events / 128 KiB; 16 state/control entries; DNS batches
of at most 50 rows / 64 KiB with a 250 ms flush. State overflow closes the socket.
Telemetry overflow sets a sticky marker outside the telemetry queue, emitted as
`resync_required` before subsequent affected telemetry. No persistent replay log
or new worker/broker is introduced.

`subscriptions_ack.data` contains generation, accepted, and (on acceptance) the
public descriptors. `dns_logs_batch.data` contains individual DNS data rows;
`resource_invalidated.data` contains resource and public device reference.
Resource frames carry generation. `screen_time_result` and `dns_statistics` are
compact invalidations on v2. Incident and identifier-only transfer notifications
remain independent of subscriptions. Unknown server events fail closed.

Delivery authorizes canonical DNS IDs using one set query, then projects public
references using another set query. The existing ownership lease remains held
through the network write: this does **not** implement E04/B6B or eliminate a
network-held DB connection. Incident audience checks precede device routing checks.
The Hub mutex is released before database or network work. Auth acknowledgement
precedes writer startup; all subsequent ordinary writes use the single writer.

## Implemented dashboard work and remaining migration

The store uses token plus effective impersonation identity, fences replaced socket
callbacks, reference counts scopes, replays current subscriptions after auth, and
accepts only the latest acknowledgement. Hidden documents release resource feeds.
Legacy and batched DNS rows share validation. Device and student views request
narrow scopes; Home requests the authorized workspace feed.

The shared read coordinator has ephemeral identity/resource keys, one read in
flight and one trailing refresh, fixed coalescing, cancellation/disposal fencing,
hidden startup handling, visible reconciliation, bounded retry backoff, separate
monotonic observation expiry, and authorization-failure clearing. It is used by
Home DNS statistics, shared incident counts (including the app badge), compliance,
VPN recovery and DNS retry. Compact recovery panels now read their own requests.
The compliance secret-hide timer remains: it is a privacy control, not polling.

Home chart/table deltas flush at most twice per second. The reconciliation map is
bounded by 2,000 rows / 1 MiB. Overflow clears deltas, labels totals incomplete,
and requests a snapshot; an earlier in-flight snapshot cannot clear that warning.
The existing table pause continues to allow chart updates. School-calendar logic
in the overview is retained and its independent 60-second expiry timer fixes a
GET spanning the observation deadline. **The overview still needs full migration
to the shared coordinator; the device screen-time and inventory loops also remain.**

## Admin ownership

`app/routers/ws.py`, `app/core/ws_manager.py`, router registration, and tests solely
for that retired implementation were removed. Repository-wide imports/callers
found no internal publisher depending on the manager; Core's authenticated
`/internal/broadcast` remains intact. A route test asserts that Admin exposes no
browser socket. The separate Operations service was not modified.

## Unmet delivery gates

This branch is **not the completed combined B2/B3 feature**. B3 durable adapters,
public operation identities, acceptance receipts/idempotency, compact operation
APIs, per-family dispatch/crash evidence, correlated inventory completion, common
operation progress UI, and associated schema/API/gateway changes are outstanding.
The full requested privacy/lifecycle/browser failure matrix and 10/100/500-device
before/after measurements are also outstanding. No efficiency numbers or physical
outcomes should be inferred from passing targeted tests.

## Validation record (2026-09-22)

Last implementation commit: `eb236e62cfea5d309ce97711f2c26f321b8ccd77`.
Upstream was fetched again before handoff and remained
`f8a3ff6a455cad56b01697a76cb35809a642da2b`. Work used an isolated worktree;
the original checkout's untracked file was not touched. No agents edited shared
files, and no production resources were used.

Environment: Linux amd64; Go 1.26.5; Node 22.23.2; npm 10.9.8;
Python 3.12.3; isolated PostgreSQL 16 Alpine. Dashboard dependencies were reused
from the existing local install; no broad dependency upgrade was made.

| Command / scope | Observed result | Limits |
| --- | --- | --- |
| `cd dashboard && npm run build` | 90 test files, 604 tests passed; vue-tsc, Vite, worker syntax and built CSP checks passed | Final recovery-panel tests use mounted Vue components; no B3 operation DTO exists to test |
| `cd services/core && go test ./...` | Passed on the last implementation commit | Unit/fixture execution, not physical-device evidence |
| `cd services/core && go vet ./...` | Passed on the last implementation commit | Static analysis |
| `cd services/core && go test -race ./internal/api -run 'Test(WSSubscriptions\|HandleWebSocket\|Hub\|CheckWS)' -count=1` | Passed | Targeted race run, not the full requested failure matrix |
| `PATH=/usr/local/go/bin:$PATH scripts/tests/core-realtime-postgres.sh` | Passed with `-race -tags=integration` | Actual sockets and isolated DB: mixed owners, references, transfer-before-write and incident boundary; includes `OwnershipGate`, `QueuedWebsocketPayload`, `OverviewScreenTimePostgres`, `MediaActivityPostgres` |
| `cd services/admin && python -m pytest tests/test_browser_websocket_owner.py tests/test_cors.py tests/test_deployment_security.py tests/test_day2_demo.py -q` | 75 passed | Uses the existing test venv; deprecated TestClient warnings remain |
| `cd dashboard && npm run test:csp` | 34 passed in Chromium and Firefox through rendered production Nginx | Canonical/alternate login, worker and negative CSP coverage; existing fixture does **not** implement authenticated v2 socket negotiation |
| `git diff --check` | Passed | Formatting only |

Socket tests initially required sandbox escalation for loopback listeners. One
automatic approval review timed out; its permitted retry succeeded. Admin tests
stalled in sandbox TestClient execution, were interrupted, and passed in a bounded
120-second authorized retry. No test failure is represented as a successful run.
PostgreSQL and browser harnesses clean only their uniquely named test resources.
No global prune, cache deletion or runner-maintenance change was performed.

The workflow selector now includes `WSSubscriptionsPostgres` while retaining
`OverviewScreenTimePostgres` and `MediaActivityPostgres`. CI uses
`pull_request_target`, so base-controlled workflow definitions can omit the new
selector. A green remote job must not be cited as executing that new integration
family without inspecting the actual command. Local integration execution above
is the present evidence. The requested 10/100/500-device measurements (frames,
bytes, HTTP phases, query counts and convergence latency) were **not performed**.
Unit assertions establish queue bounds; they are not throughput measurements.

## Deployment and rollback status

No deployment, release tag, publication, production setting change or physical
device verification occurred. This draft is not a deployable completion of B2+B3.
The implemented socket rollout is compatible with Core-first deployment: legacy
clients retain individual messages, and new dashboards detect old Core and use
legacy decoding/reconciliation. Browser rollback does not affect accepted domain
work. There are no operation schema migrations, new HTTP routes or new CORS
headers in this partial implementation; B3's additive migration/route/rollback
review remains outstanding. Existing Android Secure Lock, iOS timing and Relay
execution semantics were not modified.

## Traceability at handoff

| Scope | Status |
| --- | --- |
| E03 | Negotiated scoped delivery and focused authorization tests implemented; full matrix outstanding |
| E10 | Coordinator and several consumers migrated; overview/device/related-panel migration incomplete |
| E11 | DNS batching, bounded Home reconciliation/rendering implemented; full fixture measurements outstanding |
| E13 | Python browser socket owner retired after consumer inventory; owner/origin regression tests passed |
| E09 / S05 | Not implemented; none of the seven domain families has the requested common durable adapter/receipt/API/UI in this branch |

Timers removed: VPN/DNS five-second intervals, compliance thirty-second interval,
Home DNS sixty-second interval, and app incident-badge debounce timer. Their read
scheduling now belongs to shared resources. The overview calendar/recovery timers,
device screen-time loop and whole-device inventory loop remain, explicitly as
unmet work. No competing device-operation worker or infrastructure-control-plane
integration was introduced.

Remote CI follow-up: the initial PR head `884b71e4133e6a6fa4e7e0bcd113c70315859526`
failed Core lint on an unchecked deferred Close and import grouping. Both were
fixed in `a375d59404f541150c13d5e4069d25b720021f90`. A subsequent local Ruff check
also found and fixed import ordering in the new Admin ownership test. These are
review fixes on the same feature branch. Remote CI after the fixes is not claimed
as complete in this document; the PR checks are authoritative for current state.

## PR #55 review continuation

Continuation fetched heads on 2026-09-22: feature
`816a3db963f9005e9d5fd5ed1faaa14c22cf6e0a`, base
`f8a3ff6a455cad56b01697a76cb35809a642da2b`. Neither was reset.

R1-02: first-read failures now have four automatic retries (5/10/20/30 seconds),
with a 90-second recovery ceiling and any existing observation deadline as an
additional ceiling. Read errors retain authorized snapshots, recover independently
of pending counts, and clear without clearing mutation errors. An exhausted budget
retains the warning; external reconciliation can attempt another read but cannot
silently replenish the automatic retry budget. Authorization failures stop work.

R1-03: VPN/DNS presentation uses authenticated response `meta.server_time` (HTTP
Date for compatible servers) plus monotonic elapsed time. A single next-boundary
timer advances cooldown, waiting, expiry, and VPN evidence freshness without GETs.
History/action response data shapes are unchanged; server-time metadata is additive.
Mounted full/compact panel regressions cover early terminal results and clock jumps.

R1-04: desired/pending and accepted subscription generations are separate. A still
accepted stream is usable only while all its descriptors remain desired in the same
socket identity; removal or hiding immediately fences it. Rejection, generation-zero
rate-limit responses and five-second missing acknowledgements enter degraded state,
request read reconciliation, retry at 1/2/4 seconds, then close for reauthentication.
Stale acknowledgements cannot replace a newer pending set.

R1-05 work in progress: browsing subscriptions now bind to actual device/student
scope and rebind on identity/window changes. Mounted tests cover connected hide/show,
deduplicated recovery, preserving the oldest cursor, missing scope, late responses,
and disposal. Home recent DNS history now reconciles separately from its statistics.
Device DNS/statistics and device-state snapshots use shared, read-only reconciliation;
refresh-on-open mutations remain in a once-only initializer. Existing inventory and
screen-time operation observation are still pending the Stage 3 implementation.

These are review-fix checkpoints, not satisfaction of the combined delivery gates.
The earlier green base-controlled CI run does not cover WSSubscriptionsPostgres or
any new Stage 3 tests. Exact-head CI and measurements remain required.
