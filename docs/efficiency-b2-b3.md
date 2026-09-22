# Efficiency B2 + B3 implementation record

PR: [#55](https://github.com/ilgax/Vidi/pull/55), branch
`feat/efficiency-b2-b3-realtime-operations`. Draft until the validation gates below
are closed. No deployment or physical-device validation has been performed.

Original base: `f8a3ff6a455cad56b01697a76cb35809a642da2b`.
Continuation started at `816a3db963f9005e9d5fd5ed1faaa14c22cf6e0a`.
The R2 correction pass fetched both refs on 2026-09-22: feature head
`b4d4bfe00c369e901cb44af4af34d53ea1379869`, with master still at the original base.
No later feature commits were present. A pre-push fetch found master had advanced
to `f6e6328d6e91992911e0d7ff8543903690afc9f5` (PR #56). It was merged without
changing its media behavior. No-op Alembic merge revision `9a5b2c3d4e60` joins
its media-assets head and the retained operation-metadata head; both original
migrations and their data remain intact.
Work is isolated from the original checkout and its unrelated files.

## Traceability and source inventory

| Scope | Implemented behavior | Principal consumers / durable source |
| --- | --- | --- |
| E03 | Negotiated, authenticated, replaceable subscriptions; delivery-time scope/ownership/privacy checks | One Core browser socket, app control handlers, Home/student/device pages and nested browsing panels |
| E10 | Shared keyed reads, bounded recovery, independent observation expiry and server-anchored presentation | Overview aggregate, DNS snapshots/history, incident counts, device screen time/inventory, VPN/DNS/compliance/profile/access panels |
| E11 | Bounded DNS queues, encoded batches, chart/table flushes, sticky loss notification, read-only reconciliation | Durable DNS logs/statistics; DNS remains resolution activity |
| E13 | Removed Admin browser router/connection manager after caller/import and gateway inventory | Core owns `/api/ws`; authenticated Admin-to-Core publication remains; separate Operations service unchanged |
| E09 | Seven source adapters, stable public identities, atomic acceptance receipts, compact status and committed invalidations | Existing domain records and retry owners remain authoritative |
| S05 | Full-inventory command/enrollment receipt; compact observation; one app-list download per completed revision | Device detail and shared operation status; no full-device inventory polling |

| Producer / topic | Audience and scope | Reads / actions / recovery |
| --- | --- | --- |
| DNS ingestion: `dns_log`, `browsing_activity` | Current owning teacher, device/student/workspace | Bounded DNS/history/statistics reads; no mutation on resync |
| DNS delivery: `dns_statistics` | Subscribed resource, compact v2 invalidation | One invalidation/second/resource plus trailing; Home/device/student snapshots |
| Screen-time ingestion: `screen_time_result` | Current owning teacher, device/student/workspace | Overview's one aggregate read or device snapshot; explicit collection POST only |
| Health ingestion: `device_health` | Current owning teacher, device/student/workspace | Device snapshot and recovery-panel evidence |
| User-switch ingestion: `android_user_switch` | Current owning teacher, device/student/workspace | Device bounded switch history; no orphan Home raw listener |
| Incident delivery: `incident_updated` | Existing teacher/dev/both and affected-student authorization | App badge, Home/incident/compliance counts; selective teacher/developer push unchanged |
| Transfer: `student_transferred` | Old/new teacher, identifier-only exception | App clears ownership scope, caches and queued work; no student payload |
| Operation source triggers: `operation_updated` | Authorized subscribed device/student/workspace | Compact public ID/version hint after commit; snapshots recover lost notifications |
| `/internal/broadcast` | Authenticated internal sender, delivery authorization still applies | Existing publication mechanism, no durable event log |

`alert`/`alert_resolved` have compatibility listeners but no active scoped producer
was found. The separate **Operations manager/executor** is not used by these device
operations. Relay network observations, DNS, media playback and foreground usage
remain separate measures. B1B/B4/B5/B6/B7/B8 are excluded.

## Socket contract

Authentication is the first frame at `/api/ws`; credentials never enter URLs or
subscription descriptors. `protocol_version:2` negotiates v2 and is acknowledged
in `auth_ok`; omission selects individually shaped legacy messages. Unknown
explicit versions are rejected. A new dashboard accepts an old Core's legacy
`auth_ok` without waiting for subscription acknowledgements. Legacy delivery has
no claimed scoped-bandwidth savings.

`subscriptions_set` atomically replaces the entire set, including empty sets.
Each descriptor names one allowlisted topic and exactly one scope:
`authorized:true`, `device:"dvc_..."`, or `student:"..."`. Real dev raw IDs follow
the existing contract. The allowlist is `dns_log`, `dns_statistics`,
`screen_time_result`, `device_health`, `android_user_switch`, `browsing_activity`,
and `operation_updated`. V2 starts with no resource subscriptions. Incident and
identifier-only ownership/control notifications remain independent of raw feeds.

Generation is a positive JS-safe integer. Identical repetitions are idempotent;
stale/conflicting generations do not replace the accepted set. Invalid resources
are rejected without revealing existence. Client desired/pending and accepted
sets are separate. A rejected addition may retain only streams still fully within
the current desired scope; removals/hidden/identity changes never revive old data.
An acknowledgement timeout is five seconds; coalesced recovery uses 1/2/4-second
retries, then reconnect. Generation-zero rate rejection is handled explicitly.
The UI reports degraded state and requests authorized snapshots during recovery.

Limits are constants: 32 descriptors, 16 KiB input, five replacements/second with
burst ten, 128 telemetry events/128 KiB, 16 state entries, 50 DNS rows/64 KiB per
batch and a 250 ms flush. DNS-statistics invalidations coalesce by subscribed
resource rather than source device; a 500-device workspace uses one state key.
Operation hints coalesce by operation/version. Telemetry loss sets an out-of-band
sticky marker; `resync_required` precedes subsequent affected telemetry. State
lane overflow closes the socket. There is one ordinary writer and no replay log.

Canonical IDs are authorized before projection. Batched delivery uses set-based
ownership/reference reads and rechecks the accepted generation, current teacher,
student/device scope and incident audience. Unknown server events fail closed.
The ownership gate **stays held through the protected network write**; this does
not implement B6B or remove network-held database connections. Hub map locks do
not enclose DB/network calls.

Client identity includes session/account and effective impersonation target. Old
callbacks are fenced. Subscriptions are reference counted with disposers. Hidden
pages release resource streams; visible return/reconnect/resync reads each active
resource without repeating refresh-on-open mutations. Device/student child
browsing consumers have explicit narrow scopes. Feed and statistics loss/error
states are separate; old in-flight snapshots cannot clear a newer loss marker.

## Shared reads and UI

Keys include actor/session version, effective scope, ownership generation,
resource/endpoint, target and window/filters. The ephemeral registry is capped at
128 resources; no persistent student cache is introduced. Consumers share one
GET and one trailing read. Events coalesce at 300 ms (DNS statistics one second)
without indefinite debounce. Scope changes abort/fence reads and final disposal
removes timers/listeners. Initially hidden consumers do not start reads.

Initial read recovery does not require an earlier snapshot: four retries at
5/10/20/30 seconds within a 90-second read budget, respecting Retry-After even
for manual reads. This recovery budget is independent of expired fast observation;
passive scheduling cannot reset exhausted error recovery. Overview explicitly
retains its own collection-observation recovery limit. Authorization failures clear state and stop work.
Transient errors retain a dated authorized snapshot. Read warnings, mutation
uncertainty and device outcomes are separate. A successful GET cannot confirm a
lost POST. Status observation is five seconds for a bounded foreground session,
then visible-only 30 seconds for still-pending work. An authenticated expiry bounds
healthy monitoring; a final bounded read may reconcile an elapsed boundary without
manufacturing a terminal failure. Persistent desired state has no synthetic expiry.
A newly accepted identity may start its own session; an old expired session is not
restarted by reconnect or a late read. Expiry has its own monotonic timer.

Overview remains one aggregate read and preserves strict numerical/category/
coverage validation, server-anchored school calendar, straddle protection,
independent midnight scheduling/recovery, hidden startup and collection warnings.
Receipt recovery confirms a lost collection POST without resubmitting it. Its
60-second observation is separate from the source request's ten-minute lifetime.
VPN/DNS eligibility and health freshness use authenticated server time plus
monotonic elapsed time and one next-boundary timer, independent of settled GETs.

Removed loops: overview custom polling/coalescing, device screen-time polling,
full-device iOS app polling, VPN/DNS history polling, profile-integrity interval,
and Access Requests' five-second interval. Compliance retains its 30-second
visible fallback via the coordinator and its separate secret-hide privacy timer.
Presentation-only relative-date timers remain. Existing confirmations and EN/TR
text remain, with a compact shared operation status at existing controls.

DNS chart/table flushes are capped at two/second except authoritative snapshot or
window replacement. Reconciliation deltas are capped at 2,000 rows/1 MiB; overflow
clears deltas, marks totals incomplete and requests a snapshot. Table pause does
not pause chart updates. Feed/dedup buffers remain finite; no global-ID gaps are
inferred. Ownership/window/disposal fences clear old buffers.

## Source adapters and evidence

| Family | Authoritative source / dispatch owner | Projection and completion evidence |
| --- | --- | --- |
| Android screen time (including overview) | `screen_time_requests`, entries/snapshots; existing authenticated check-in reconciliation | Pending is waiting; permission denial is rejected; only a committed snapshot verifies collection. Existing ten-minute TTL/retention/weighting preserved |
| Android VPN recovery | `vpn_recovery_requests` and authenticated reports; existing pending reconciliation | Requested/received/recovering remain distinct; succeeded/already-running are device-reported tunnel evidence; consent/background restrictions retained |
| Android DNS retry | `dns_retry_requests` and reports; existing pending reconciliation | Received/checking distinct; `still_degraded` is terminal with unsuccessful protection outcome, not transport failure; unsupported platforms unchanged |
| iOS full inventory | Full `ios:InstalledAppList` command plus `mdm_inventory_receipts`; existing profile/inventory worker | Verified only after full inventory and receipt commit together for matching command/purpose/enrollment. Empty full inventory is valid; filtered compliance/remediation scans cannot complete it |
| iOS status | ProfileList plus conditionally stale DeviceInformation; bounded linked child summaries | Composite waiting/partial progress; persisted per-command inventory receipts. Existing 15-minute stale-pending policy and manual pending nudge retained |
| iOS desired-profile repair | Existing repair jobs, desired hash/revision, command and observed profile records; existing Relay/profile reconciler | OS ACK enters verifying; matching subsequent profile evidence verifies presence/absence. Newer desired hash/enrollment supersedes old evidence. Relay archives remain encrypted |
| Android/iOS lock | Existing desired revision and device/MDM evidence | Android matching revision is reported applied, never physical proof and never generically expired. Newer Unlock/authoritative unenrollment preserved. iOS DeviceLock ACK lacks physical proof; timed semantics remain, and clearing server intent cannot unlock the OS screen |

Ordinary reads never create commands. Source triggers allocate random public
`op_<128-bit hex>` IDs in the accepting transaction; source FKs and deletion rules
bound identity lifetime. Metadata-only backfill makes existing rows discoverable
without resending work or inventing historical milestones. Versions increment
only for persisted meaningful changes. Source enrollment retirement prevents old
Android requests from redispatching after reactivation; it does not clear Secure
Lock or invent a generic lock TTL. Source-retired requests project cancellation;
new enrollment projects supersession.

The existing profile/inventory worker repairs the demonstrated trusted-read and
iOS DeviceLock commit-to-dispatch gap: committed 30-second claims, ten candidates
per tick, bounded attempts/backoff, ten-second transport timeout, same UUID, and a
restricted NanoMDM durable queue/result lookup before retries. Transport ambiguity
remains pending. Desired Relay removal uses the existing Relay dispatcher with
committed claims and current-intent checks; InstallProfile keeps its encrypted
specialized path. No second sender/worker or arbitrary plist API was added.

## Additive schema / API

Core migration `device_operations_20260922` adds source-linked
`device_operations`, 24-hour minimal `device_operation_receipts`, bounded composite
`device_operation_commands`, `mdm_inventory_receipts`, inventory correlation
columns and trusted-command dispatch metadata. It stores no generic action body,
profile archive, secret, push token or lock presentation. Device/source/user
purges cascade and can shorten receipt retention. Lock identity history is capped
at 100 prior revisions. Receipt cleanup is bounded at 500 rows/worker tick.

Admin Alembic `d5e6f7a8b9c0` follows `c4d5e6f7a8b9` and extends the existing strict
blackbox validator with the three safe profile-integrity scalar keys already
emitted by Core. The real production chain exposed this existing validator/trigger
mismatch. Secret/type/size checks remain. The additive allowlist is retained on
rollback while older Core writers can still emit those keys. Core schema ownership
exclusions cover all new tables/columns.

NanoMDM initialization adds restricted `vidi_device_operation_queue` for trusted
read/lock/remove results. It excludes InstallProfile/archive bodies and grants
only the existing dedicated Core reader. Existing Relay role CONNECT/encryption/
authentication contracts remain unchanged.

Authenticated Core endpoints (literal lookup registered first):

- `GET /api/teacher/devices/{id}/operations`: active set separate from recent
  history, default 20/max 50, public cursor, bounded active source scopes.
- `GET /api/teacher/operations/{operation_id}`: one compact versioned projection.
- `GET /api/teacher/operations/lookup?client_request_id=UUID`: actor/effective-role/
  context-bound read-only acceptance recovery; missing is unconfirmed, not rejected.

All reads have authoritative `meta.server_time` and real non-2xx failures. There
is no inventory body/enrichment/`attachIOSStatus` in operation reads. Set-based
source/child loading measured five handler data queries at page limits 20 and 50,
including the handler ownership check but excluding middleware/privacy work.
Production/day2 routes select Core. Browser CORS covers `Idempotency-Key`; exact
origins and CSP are unchanged.

Existing action response `data` shapes/statuses are retained; `meta.operation`
adds stable identity. UUID keys are actor/effective-context scoped, input-digest/
canonical-target/enrollment bound, transactionally serialized and reauthorized
before replay. Changed intent returns 409. No-header clients retain natural
pending deduplication. Overview receipts preserve aggregate counts without a
per-device frontend fan-out; no-op repairs have confirmed no-change receipts.
A repair deferred by Relay's existing observation freshness gate retains its
legacy HTTP 200 no-op response; it never attaches an old failed command as newly
accepted work. Matching keyed replays return the same no-change receipt.

Version-2 session hints contain only action/operation IDs and creation/expiry times,
with 24-hour retention and a 64-entry limit. Keys bind actor UUID, authentication
version, effective teacher/self context, public target and family; neither JWTs
nor the ephemeral ownership counter are persisted. Cold startup keeps matching
hints while invalidating memory caches. Token rotation preserves the same context;
logout, account/impersonation/version changes and ownership invalidation clear
hints and fence late results. Invalid/obsolete storage is discarded safely.
Expired confirmed hints no longer represent an unresolved action and do not
block ordinary refresh-on-open; an expired unresolved hint cannot silently
resubmit its intent on the returning visit. An ambiguous inventory acceptance
is looked up on reload before any refresh-on-open submission. Missing/expired
receipt does not silently resubmit that intent; an explicit new action is needed.
A committed revision is fetched once across mounted consumers, including empty
inventory; download errors retry reads, never a scan. Navigation or browser timeout
ends observation, not accepted work. A recovered terminal inventory receipt is
consumed as the prior action; it suppresses that visit's automatic resubmission.
Ordinary visits and explicit refresh retain their existing behavior.

Shared operation copy is selected by kind, state, result code and evidence.
Server-only iOS lock clearing explicitly cannot remotely unlock the iPad; OS lock
acknowledgement and Android applied-revision reports do not assert physical lock
verification. DNS `still_degraded` remains unsuccessful protection, and profile
acknowledgement awaits observed evidence. Unknown evidence has neutral copy.
English and Turkish use the same tested presentation mapping; current protection
health remains separate from historical operation progress.

## Validation and remaining gates

Local environment: Linux amd64, Go 1.26.5, Node 22.23.2/npm 10.9.8, Python 3.12.3,
Vitest 4.1.10. PostgreSQL fixtures use the pinned PostgreSQL-16 Timescale image and
real Admin Alembic then Core migration chain (Core applied twice). Only uniquely
named test containers/volumes/artifacts are cleaned; no production access/prune.

Passed checkpoints during continuation (not yet final-head CI):

- Full Core `go test -race ./...` and `go vet ./...`.
- Dashboard build/unit: 93 files/632 tests; `vue-tsc -b`, Vite, worker syntax and built CSP checks passed.
- All 530 Admin tests with isolated PostgreSQL, including real production-chain
  operation probe, route ownership, migration and schema ownership; Ruff passed.
- Broad existing Core PostgreSQL selections retained overview/media/ownership/
  socket/Relay/profile/app-access/removal and DB migration families.
- Seven-family production-chain probe: concurrent acceptance, actor lookup,
  retention, current intent/enrollment, empty inventory correlation, actual Android
  results, composite status, observed profile evidence, lost NanoMDM response,
  actual acceptance-process exit, two-worker claim and committed authenticated v2 notification.
- Rendered production Nginx: all 38 Chromium/Firefox tests passed (the existing 34
  CSP/login/worker checks plus four real Core authenticated-v2 inventory workflows
  across canonical/alternate origins). No CSP bypass or production credentials.
- Actual sockets at 10/100/500 devices: legacy/v2 paced fixtures pass, zero foreign
  raw rows on v2 one-device view and zero raw rows on hidden/non-DNS views. Detailed
  [HTTP/render/overflow measurements](efficiency-b2-b3-validation.md) distinguish
  fixture behavior from production estimates.

**Unmet gate at this local evidence checkpoint:** exact-head reviewed CI
execution and selector inspection. The PR records the subsequent run and checkout
SHA separately; these local results do not substitute for that gate. Physical Android/iOS devices and deployment remain
unverified. Passing a fixture does not establish physical OS behavior. Keep PR #55
draft while required delivery evidence remains unavailable.

CI trust boundary: `pull_request_target` uses base-controlled workflow definitions.
Run 35711612564 at 816a3db did not run `WSSubscriptionsPostgres`; its green result is
not new-feature coverage. The feature workflow retains old overview/media selectors,
adds the socket family, executes the real-chain operation probe through Admin tests,
and extends the existing one-worker browser job. Use reviewed manual dispatch on
the exact feature SHA and inspect actual checkout/commands; never merge to activate
new tests or weaken trust/permissions. Full Core race is distinct from Relay race.

## Deployment / rollback (not performed)

Use the existing immutable release mechanism: additive Admin/Core migrations and
restricted NanoMDM view/grant first, compatible Core/proxy routes next, dashboard
last. Verify the restricted Nano reader against the new view before enabling the
new dispatcher. Legacy clients remain authorized through their documented mode.
Retain additive schema on code rollback; do not delete pending accepted work,
rewind unrelated Relay/media/security migrations or remove ownership/privacy gates.
Browser rollback is not cancellation. No tag, release, publication, merge or
production deployment is authorized or performed by this PR continuation.
