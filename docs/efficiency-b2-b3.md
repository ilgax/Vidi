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
