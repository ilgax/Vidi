# Alerts v2

Alerts v2 consumes authenticated device and infrastructure evidence through durable incidents. Activation is mandatory; legacy scoring, score thresholds, alert generation and its push sender have been removed. Historical alert reads and the rolling-replica write fence remain. Device protection, enrollment, policy enforcement and management/DNS status are independently owned.

## Integration boundaries

| Source | Responsibility |
| --- | --- |
| Core check-in, protection health and minute reconciliation | Persist health and emit supported conditions; reuse existing monitoring schedules and DNS grace |
| Android user-switch ledger | Preserve transactional intervals/overflow accounting; project current state and completed history |
| VPN recovery | Reuse the authenticated request/controller path and reported outcomes; see [VPN resilience](android-vpn-resilience-v2.md) |
| MDM webhook, command results and repair jobs | Correlate durable results before projecting incidents; queue acceptance and push delivery are not device recovery |
| iOS compliance source/worker | Apply scoped app evidence through this engine; see [iOS app compliance](ios-app-compliance.md) |
| Admin removal/deactivation | Retain ownership and enrollment semantics; the database fence suppresses writes from older replicas |
| Dashboard and browser FCM | Fetch ownership-scoped projections, acknowledge per user, and recheck token ownership before delivery |

Diagnostics and logs are not automatically incidents. Unsupported intent,
identity, consent-revocation or infrastructure detectors require reliable
positive evidence before their catalog entries can be enabled.

## Audience and presentation

| Audience | Meaning | Severity | Push |
| --- | --- | --- | --- |
| Teacher | Student/device consequences a teacher can understand | Info, Warning, Critical | Only explicitly allowlisted, confirmed protection removal |
| Dev | Vidi infrastructure and internal failures | Warning: no current user impact. Critical: current student/teacher impact | Every new incident and each meaningful Warning-to-Critical escalation |
| Both | Shared system failure with a separate teacher consequence | Separate teacher/dev severities and text | Dev policy; teacher policy remains independent |

Teacher Attention includes unresolved Critical and attention-eligible Warning incidents. Acknowledged incidents remain until recovery; the navigation badge counts only unacknowledged Attention incidents. All Activity includes suppressed and recovered activity for thirty days. System Alerts has Active/History and a badge counting unresolved system incidents the viewing dev has not acknowledged. The Metrics view uses the current System Alerts count; the old Admin `open_alerts` response field remains a legacy compatibility metric.

Teachers receive type-based explanations and actions, never arbitrary diagnostic JSON. System details expose bounded structured evidence, affected devices, severity, retry counts and timeline. English/Turkish dashboard dictionaries and the embedded push message catalog render structured types; strings are not detection inputs. Dashboard locale changes persist the preferred push language, defaulting to English before a preference exists.

## Engine and schema

Core owns the additive `alerts_v2_20260908` migration through its existing `publish_schema_migrations` ledger. Startup migrations serialize through a transaction advisory lock. The migration creates incidents, events, affected membership, per-user acknowledgements, student mutes, preferences/locales, queued deliveries, per-token delivery receipts, and durable source/repair receipts. It adds a nullable removal-source column to devices. It drops no legacy table or column.

`ObserveIncident` centralizes policy, suppression, lifecycle, timeline, deduplication and delivery enqueueing. A transaction advisory lock plus a partial unique active `dedup_key` index protects concurrent creators. Teacher device keys use type/device; shared roots use type/stable failure key. Events are normalized rows, diagnostics are bounded to 16 KiB, and unchanged observations generally throttle last-seen writes to five minutes. Fresh-evidence policies persist each new source timestamp separately in diagnostics so write throttling cannot extend evidence validity.

State is detected, recovering, active or resolved; not all incidents visit every state. Only actual repair actions enter recovering. Healthy evidence starts a default five-minute stability window; it does not erase acknowledgement or immediately hide unresolved Critical incidents. Failure during the window increments occurrence count. Four failures in thirty minutes promotes configurable VPN/DNS instability to Attention. A failure after stable resolution creates a new incident. Authorized device removal is a discrete resolved informational event, idempotent by device/removal timestamp.

Core reconciles durable device state once per minute in pages of 100, alongside immediate check-in observations. Timings have minute-level worker precision. Presence incidents use the latest authenticated management or DNS contact, while the existing management-status dimension remains independent. A powered-off device groups absence-derived DNS, management and connectivity symptoms under one offline root. Fresh protection failures become unevaluable when their own evidence expires. Actual repair-job transitions are recorded once per durable job/state, and existing repair execution remains unchanged.

Android switch overflow accounting remains in the source transaction even with v2 enabled, and new Core explicitly bypasses the legacy switch-alert INSERT. Completed intervals accepted after cutover enqueue projection work transactionally using device/client-event identity. A bounded worker projects resolved informational interval records, separate from the current-state incident. They carry actual start/return/duration plus the server observation time, have past-tense teacher presentation, and never enter Attention or push. Closure/duration updates reuse the same interval identity; older intervals cannot overwrite newer current state. The projector and source writer use the same device-first lock ordering. Projection failure leaves a pending receipt for restart recovery, with no full-history heartbeat scan or blind legacy backfill.

## Evidence and timed device incidents

The catalog exposes an explicit evidence class. Absence is weak evidence: it
cannot become Critical through duration, recurrence, impact flags or preferences.
Fresh evidence requires a current source observation; confirmed state changes
retain their immediate semantics. Persistent state policies cover updates and
other intentionally long-lived conditions.

| Type | Warning | Attention | Critical | Evidence |
| --- | --- | --- | --- | --- |
| device_offline, dns_missing, mdm_unavailable, connectivity_unstable | 6 h | 18 h | Never | Absence |
| vpn_offline | 5 min | 15 min | 30 min | Fresh |
| dns_degraded, private_dns_interference, background_blocked | 15 min | 1 h | 3 h | Fresh |
| notification_access_revoked, overlay_permission_revoked, app_blocking_unavailable, notification_blocking_unavailable | 5 min | 15 min | 1 h | Fresh |
| companion_missing | 1 h | 6 h | Never | Fresh |
| required_update, companion_outdated | Immediate | 24 h | 72 h | Persistent state |
| device_admin_revoked, usage_access_revoked, vpn_permission_revoked, mdm_removed, vidi_disabled, vidi_uninstalled | Immediate Critical/Attention when confirmed | Immediate | Immediate | Confirmed |

Critical for conditional enforcement failures still requires established impact.
Existing positively observed VPN/DNS recurrence can enter Warning/Attention
earlier; it does not bypass freshness or establish Critical. Warning/Attention
preferences remain configurable and cannot enable Critical for absence.

The worker uses five minutes without management or DNS contact to establish
unreachability internally. This is separate from the six-hour teacher warning.
The offline parent transaction roots all catalog-defined absence children,
clears their pending trigger/recovery clocks, and removes independent Attention.
It preserves episode IDs and history. A child cannot be created from offline
silence. Confirmed tamper and explicit shared-service roots remain independent.

On restored contact, children are evaluated afresh without waiting for the
parent's recovery stability window. Existing child clocks restart at their next
applicable observation. New children cannot backdate before restored contact.
DNS detection starts only after applicable enrollment/recovery warmup and never
backdates to pre-offline DNS traffic. Thus twelve hours offline do not count
toward a subsequent DNS warning: six new monitored hours are required.
A different failure or warmup makes DNS absence unevaluable, not healthy.

Absence elapsed time is the union of expected monitoring windows between the
armed time and now. Overlapping schedules count once; overnight windows and
timezone/DST boundaries are respected. Unmonitored hours add no time, including
across process restarts. No configured schedule means continuous monitoring.
Fresh failures retain their existing schedule applicability.

Fresh reports expire after five minutes. Replaying cached protection health
retains its original server receipt timestamp. Expired, missing or unknown
signals clear trigger and recovery continuity, remain unresolved history, and
leave Attention until a new applicable report arrives. A gap longer than the
freshness window restarts grace even if the worker missed the gap. Fresh healthy
reports must sustain the separate five-minute recovery window. Confirmed tamper
and persistent update policies do not use this expiry rule.

No migration is needed: the model uses existing monitored_since, root_id and a
reserved evidence_observed_at field in incident diagnostics (not teacher copy).
Resolved history is untouched. Active legacy fresh incidents rearm when their
first new trustworthy report arrives; obsolete offline roots on DNS degradation
are removed without disturbing backend roots. Drain older Core workers during
rollout because their elapsed-time rules differ. Existing unwired catalog types
remain unwired until their required telemetry exists.

## Signals wired today

| Type | Evidence and defaults |
| --- | --- |
| Runner disk pressure | Dedicated authenticated filesystem observations; DEV/system only, immediate Warning/Attention at 80%, Critical/impact at 90%, resolves below 75%. Safe Docker cleanup and job interlock run on the host; one current-state source receipt per stable runner name. See [runner maintenance](runner-maintenance.md) |
| Restricted iOS app installed | Authenticated scoped MDM snapshot, separate per device/enrollment/bundle; immediate Warning/Attention, Confirmed=false, Stability=0 for fresh absence, no teacher push |
| VPN offline | Explicit inactive VPN health; Warning 5 min, Attention 15 min, Critical 30 min; repeated instability or persistence enters Attention; no teacher push |
| Repeated VPN interruptions | Reported episode after three losses in ten minutes; immediate Warning/Attention, schedule-aware; resolves after ten uninterrupted healthy minutes; no teacher push |
| Always-on disabled | Fresh verified disabled observation; immediate Warning/setup Attention, resolves on fresh enabled evidence; unknown/stale values do not assert disablement; no teacher push |
| VPN consent required | Explicit preparation-required recovery state; immediate actionable Warning/Attention, never proof of misconduct; no teacher push |
| DNS degraded | Explicit degraded protection health; Warning 15 min, Attention 1 h, Critical 3 h, earlier Attention for repetition; no teacher push |
| Device offline | No current contact; Warning 6 h, Attention 18 h, never Critical from elapsed time; no push |
| DNS missing | Management contact without expected DNS, respecting existing enrollment/recovery grace; Warning 6 h, Attention 18 h, never Critical from elapsed time; no push |
| Device Admin revoked | Explicit inactive report; immediate Critical, Attention and teacher push |
| Usage Access revoked | Explicit denied report; immediate Critical/Attention, no push |
| Notification/overlay access lost | Fresh permission health; Warning after 5 min, Attention after 15 min with currently applicable blocking policy, Critical after 1 h of required enforcement impairment; no push |
| MDM removed | Authenticated MDM CheckOut; immediate Critical/Attention and teacher push. Authorized unenrollment/deactivation is separate quiet activity |
| Android user switch | Durable reported background/foreground state; Warning/Attention, no push; detailed client interval history is preserved |
| MDM pipeline failure | Latest terminal command result per device/purpose, grouped by request type. Failed InstallProfile/DeviceLock/Settings indicates impact; manual inventory failures remain Warning. Required, due iOS compliance technical failures can establish impact; missing responses alone cannot. Queuing a retry is not recovery; acknowledged results supersede failures |
| FCM delivery failure | Shared provider-failure delivery backlog; Critical while intended user delivery is impaired. Missing registered tokens do not diagnose infrastructure failure |
| DNS backend outage | At least two fresh devices reporting sustained HTTP 5xx degradation for 2 min. One Both root groups their DNS symptoms. Teacher counts include only owned, currently impacted, unmuted students; dev sees global membership |
| Database capacity | Live connection pressure or a transaction idle for over a minute; Warning only. Failed database reads leave recovery unverified |
| Notification queue / repair expiry worker delayed | Work at least five minutes past its due processing time; Warning only. Future retries and the detector's own notification jobs are excluded |
| Host capacity, service, schedule or worker failure | Validated executor observations with explicit freshness and five minutes of healthy evidence for recovery; Warning only. Missing observations never establish health |

MDM reconciliation deduplicates devices within each shared request-type root
and ORs impact across their currently failed purposes. `failed_devices` counts
devices, not commands. A serialized transaction covers the evidence snapshot,
complete membership batch, final root severity/lifecycle and delivery enqueueing;
WebSocket notifications are deferred until commit. A manual inventory failure
and an impacting compliance failure on the same device remain one Critical
membership without repeated escalation pushes. Recovery is considered only
after all purposes; one remaining manual failure leaves Warning, and complete
recovery retains the existing stability window. Real new incidents and genuine
Warning-to-Critical changes still enqueue developer delivery.

Compliance consumes explicit APNs `push_error` outcomes even on HTTP 200/207.
The original command stays pending with sticky technical-failure evidence.
Successful queueing or nudging is not device-check recovery. Acknowledged device
evidence supersedes the applicable failure, and conditional dispatcher updates
cannot overwrite an already accepted terminal result.

DNS root membership ends on positive monitored health or ended enrollment. Stale evidence clears asserted current impact but leaves the root Warning while recovery is unknown. It cannot falsely resolve an outage from silence. Fresh scheduled impact is recomputed across the whole affected batch before severity changes, avoiding intermediate push oscillation.

The full policy catalog is returned by the catalog API with `wired`. Catalog-only entries include explicit VPN consent revocation, uninstall/disable intent, recoverable background restriction, positively established Private DNS interference, update overdue, companion absence/version, trusted-clock enforcement failure, separate app/notification enforcement failure, and management-communication impairment. Current health data cannot reliably establish these independent conditions. App quotas remain device-local; a configured allowance is not evidence of exhaustion.

Database capacity, overdue notification work, repair-expiry processing and the
bounded host-health feed now have dedicated producers. Their evidence and limits
are described in [Operations alerts](operations-recovery.md#background-work-alerts)
and [host-health alerts](operations-recovery.md#host-health-alerts). These producers
require Core and PostgreSQL; the separate Operations monitor detects application
outages and delivers notifications independently.

Other system catalog entries remain unwired: separate APNs/authentication/identity
problems, invariant violations, enrollment outages, reconciliation loops,
certificate expiry and generic dependency failures still need dedicated evidence.
Existing logs and Sentry are not blindly ingested. Android VPN resilience supplies
bounded recovery diagnostics and authenticated teacher-request receipt/results.
These record observed outcomes, not retries or success inferred from a push. See
[the recovery lifecycle](android-vpn-resilience-v2.md#authenticated-teacher-request-lifecycle).

## Schedules and settings

The engine reuses `isStudentInActiveHours` and `scheduleActiveAt`, including overnight windows and no-schedule-means-monitored behavior. Absence conditions and the explicitly schedule-aware iOS app compliance type may be recorded outside hours but are suppressed from Attention; monitored escalation timing restarts after observed off-hours suppression. Confirmed removal/revocation types bypass schedules and mutes.

Teachers can mute a student for 30/60/120 minutes, until monitoring resumes, or a custom future time up to seven days. Until-monitoring is accepted only while outside the student's active schedule and is cleared when that schedule resumes. Mute does not alter device protection. Shared-outage presentation respects each owner's student mute without suppressing another teacher or developer.

Advanced preferences cover eligible lower-priority visibility, warning Attention, warning/attention timing, and repeat threshold (2–20). Server validation rejects tamper/Critical-type configuration and timing beyond fixed safety escalation limits. Critical escalation itself is deliberately not configurable. A lower-priority visibility preference marks history suppressed; it never hides Critical.

## API and realtime

All routes use the existing teacher authentication middleware. System routes additionally require the effective `dev` role; teacher routes remain ownership-scoped even for a dev user.

| Method/path beneath `/api/teacher` | Behavior |
| --- | --- |
| GET `incidents` / `system-incidents` | Filtered page; `view=attention|history`, `limit` 1–100 (default 50), bounded offset |
| GET either collection `/{id}` | Incident, events (100 plus cursor), affected devices (100 plus offset) |
| POST either collection `/{id}/acknowledge` | Idempotent per-user acknowledgement; no resolution mutation |
| GET `incidents/counts` | Separate teacher/dev navigation counts |
| GET `incidents/catalog` | Audience-appropriate policy metadata and wired flags |
| GET/PUT `incidents/preferences/{type}` | Owner-specific validated preferences |
| PUT/DELETE `incidents/mutes/{student_id}` | Owned-student temporary mute/unmute |
| PUT `incidents/locale` | English/Turkish push locale |
| GET `incidents/legacy` | Explicitly labeled read-only legacy history, pages of 50 |

Lists support student/device, severity, type, active/resolved, acknowledgement, RFC3339 from/to (last observed time), name search and component. Optional `id` restricts a list to one incident while preserving every other filter, enabling scoped realtime membership checks. Detail uses `after` event ID and `affected_offset`. Responses retain the existing `data` envelope.

`incident_updated` WebSocket events contain only an incident ID and are routed to current authorized owners/devs. Clients fetch only that incident against applied server filters; acknowledgements refresh only the relevant user's count. Reconnection refreshes the current page. Detail projection, event metadata, affected lists, search and acknowledgement all enforce ownership. No API lets a teacher set resolved_at.

## Delivery and cutover

Incident changes and enqueueing commit together. A delivery worker uses row locks with SKIP LOCKED across replicas, rechecks active user/role/student ownership and current token ownership, and persists successful token receipts. Retries back off up to sixty minutes. Dev deliveries include Warning creations; routine metadata/recovery updates do not enqueue another push. The additive `alerts_v2_review_20260908` migration adds projection receipts, terminal registration rejections and outbox outcomes (`pending`, `delivered`, `undeliverable`, `no_recipient`) with `completed_at`. Only actual successful target delivery sets `delivered_at`. A recipient with successful and permanently rejected registrations can complete successfully; all-rejected and no-recipient deliveries complete without claiming success. Terminal token outcomes cannot create a provider incident.

Firebase SDK v3.13.0 structured helpers distinguish provider/transient, credential/configuration, payload and registration errors. This SDK conflates canonical NOT_FOUND with UNREGISTERED, so the send boundary additionally retains bounded token-specific FcmError evidence; generic project-not-found errors never retire registrations. Retirement conditionally matches the original token, owner and PostgreSQL row version (`xmin`), preserving refreshed/reassigned registrations. Transient, credential and payload failures retain registrations, retry with bounded backoff and remain dev-visible while delivery is impaired. Successful per-token receipts survive other-target retries. Old generic `provider_failure` rows retain their queue/receipts, become `legacy_unclassified`, and are retried for fresh evidence; while unknown they do not assert current impact. Drain older delivery workers during the rollout because they do not understand the new terminal outcomes.

Provider acceptance followed by a database crash is an unavoidable at-least-once window; stable notification tags collapse duplicate visible notifications where supported. Live Firebase delivery is not part of the disposable test suite.

Deploy after the normal Admin Alembic migrations. Start the new Core before exposing the new dashboard/gateway routes. Core fails startup if migration/activation fails, then atomically enables the database cutover flag before serving. A BEFORE INSERT/UPDATE trigger turns legacy alert writes into no-ops, including writes from briefly older Admin/Core replicas. New Core also disables its legacy visible push sender and old alert mutation endpoint (410). Existing rows are neither reinterpreted nor promoted; still-current problems are observed afresh.

Drain old Core processes when activating to avoid an already-running old asynchronous push escaping the database fence. The fence prevents future legacy inserts, not network work already queued in an old process. Do not clear the flag during mixed-version rollback: old alert APIs should stay read-only. A rollback to old binaries loses current incident UI/processing until new Core/dashboard are restored, while device protection continues. This release is a code/database change, not an automatic production deployment.

Cleanup runs in batches of 1,000 after reconciliation. Only completed incidents older than thirty days are eligible; active incidents and roots needed by active children remain. Associated events/deliveries cascade with the completed incident. Legacy rows age out by their original timestamp; active v2 incidents never age out merely because first seen is old.

## Verification and follow-up

From `services/core`: `go test ./...`, `go vet ./...`, and CI-pinned `golangci-lint run ./...`. With a disposable PostgreSQL DSN in `VIDI_TEST_POSTGRES_URL`, run `go test -tags=integration ./internal/api -run '^Test(DNSLogPostgresActivityPersistence|EnrollPostgresHistoryPreserved|IncidentsPostgres.*)$' -count=1`. The existing PostgreSQL script and Core CI job run incident integration coverage. These tests create isolated schemas, never use production data, and cover concurrent deduplication, lifecycle, flapping, ownership, schedule/mute safety, correlation, cutover, malformed API input, retention and persistent delivery retries/token reassignment.

From `services/admin`: `python -m pytest tests/`, `ruff check .`, and `mypy app/`. From `dashboard`: `npm run build` (unit tests, classic service-worker validation, Vue typecheck, production build). Regression tests compile the view and all new alert-component templates through the production Vue compiler, exercise filter pagination/race behavior and preference round trips, and run all v2 switch accounting/history/delivery cases under the existing `TestIncidentsPostgres` CI filter. The full build must be rerun after formatting changes. Browser QA uses disposable synthetic records against the real compiled teacher/system views; synthetic fixtures are not shipped.

Follow-up work should add telemetry contracts and tests before enabling unwired detectors, operational impact probes, notification-and load tests for larger fleets. The current reconciliation pass has a bounded 55-second budget; fleet growth may warrant durable partitioned workers. The normalized model and batch correlation avoid history scans, but per-device policy/schedule evaluation remains work proportional to fleet size.

## Profile-only iOS app compliance

See [the integrated architecture and rollout guide](ios-app-compliance.md). The
filtered MDM source uses the existing engine, stable per-app enrollment keys,
separate detection/resolution receipt identities and durable source watermarks.
Safe typed app fields survive teacher projection without exposing raw Details.
Policy removal and monitoring ending have accurate typed lifecycle reasons;
normal scan success produces no activity row. The snapshot type alone uses
immediate absence resolution; existing stability and push defaults remain.
Webhook and stored-result recovery use the same canonical NanoMDM server
receipt timestamp. Core acceptance and projection time remain separate. Current
compliance requires a trusted receipt within fifteen minutes, coverage of the
current requested policy, and receipt at or after the newest coalesced due
obligation. Aged evidence stays historical and requests one fresh scheduled
check without changing current app incidents or the independent hourly slot.
Source sequence and observation ordering survive retries and pruning. The
additive observation-time migration and the mandatory drained UTC NanoMDM
view upgrade are documented in the linked rollout guide.

## iOS profile integrity

`ios_managed_profile_drift` records fresh missing/outdated evidence without initial
Attention or teacher push. A new positive ProfileList at >=10 minutes permits
Warning; a new positive ProfileList at >=1 hour permits Attention. Stale/offline
periods alone never escalate or recover an episode. Matching fresh evidence resolves it.

`ios_bootstrap_profile_changed` uses immediate Attention and one push per durable
episode: “Vidi enrollment profile changed.” It asserts no intent and never creates
Critical solely for manifest drift. Bootstrap is observation-only. Confirmed
CheckOut retains `mdm_removed` Critical; it closes integrity incidents and suppresses
queued bootstrap push delivery. [Evidence limits, rollout and canary](ios-profile-integrity.md).
