# Profile-only iOS app compliance

Vidi supports its manually installed Device Enrollment profile on iOS/iPadOS
16+ without installing the native Vidi app. The profile still contains MDM,
the device identity and managed DNS. This server update backfills existing
eligible enrollments; profile reinstallation is unnecessary.

App compliance defaults to **detection only**. An MDM report that a prohibited app
is installed is a policy violation, even without evidence that it was opened.
The optional 1.5.0 remediation path below requests management and removal only
for freshly confirmed App Store-vendable `always_block` apps. Vidi does not
prevent launches, collect usage, or lock a device because of a detection. Apps installed and removed between checks may be missed.
Android's actual per-app blocking remains unchanged. This feature does not
repair unrelated DNS delivery problems.

## Enrollment and Apple semantics

The bootstrap profile uses Device Enrollment and grants AccessRights 8191,
including AllowQueryApplications. Ordinary unsupervised Device Enrollment can
query user-installed third-party apps. Apple's User Enrollment is different:
it returns only managed applications even if ManagedAppsOnly is omitted.
Limited or unknown visibility never establishes absence.

See Apple's [Installed Application List schema](https://github.com/apple/device-management/blob/release/mdm/commands/application.installed.list.yaml).
The compliance command supplies a nonempty validated Identifiers array and
Items limited to Identifier, Name, Installing, AppStoreVendable,
DistributorIdentifier, AdHocCodeSigned and BetaApp. It omits ManagedAppsOnly.
Name/version are optional; a policy label or bundle ID supplies the display
fallback. Installing=true indicates downloading, not a proven installation
or clean result. Missing/malformed arrays and unexpected identifiers never
become absence. A User Enrollment response identity marks the enrollment
visibility limited. For system bundle identifiers under `com.apple.`, absence
is not established before iOS 26 (or when the OS version is unknown).

The supported bootstrap enrollment is classified as device visibility.
User Enrollment is not an enrollment path offered by Vidi. Operators importing
enrollments from another source must classify their visibility as limited or
unknown before enabling checks; do not assume a different enrollment's rights.

## Policies and timing

The existing app resolver supplies always_block and unexpired temporary_block
rules, with teacher/student/device ownership, inheritance and disablement.
Identifiers are iOS bundle IDs; names and Android mappings are never matching
inputs. Daily/weekly allowances and usage enforcement are not supported on iOS.
The current bounded scope limit is 200 active prohibited identifiers per device;
larger or invalid stored policies surface as unavailable and are retried without
issuing an unfiltered query.
The existing resolver selects the student's owning teacher's rules. Direct
developer-authored app rules do not acquire the newer DNS developer-priority
behavior; that pre-existing shared-policy limitation is outside this feature.

A 32-byte cryptographically random secret is generated for each local
enrollment generation and encrypted with AES-256-GCM. The slot is derived using
HMAC-SHA256 over UTF-8
`vidi/ios-app-compliance/v1:<generation>:<UTC-hour-bucket>`.
The first eight digest bytes, interpreted as an unsigned big-endian integer
modulo 3600, select a second within that server UTC clock hour.

The current slot and scheduling state persist across restarts and replicas.
Seed regeneration changes future hours, while retaining the current slot,
enrollment identity, episodes and historical correlation. Different devices
and hours may coincidentally select the same offset.

One random point per clock hour can leave almost two hours between adjacent
checks. It is not a rolling 60-minute guarantee. Dispatch is polled in bounded
batches (10-second worker cadence, 20-second enrollment reconsideration);
leases, load, APNs and the device can delay execution. Scheduled, dispatch
attempt, result receipt, Core acceptance and projection timestamps are distinct.

Automatic dispatch reuses student schedules, including overnight periods and
no-schedule-means-monitored behavior. Off-hours slots are skipped. Monitoring
resumption, enrollment, policy changes and overdue reconnection request one
coalesced catch-up. Extra checks and manual inventory do not move the hourly
slot. A durable follow-up marker covers policy changes during a pending scan.
Offline devices retain one outstanding command, not an hourly command backlog.

Overdue means a required due obligation remains unsatisfied after a 15-minute
delivery grace. It is never calculated simply as last success older than an
hour. Presence evidence remains independent: an unresolved violation can
coexist with an overdue or unavailable check. A pending/APNs-accepted command,
profile presence or MDM connectivity is not a successful app check.

`due_since` retains the oldest unmet obligation for that delivery grace;
`required_at` records the newest obligation coalesced into the pending check.
Enrollment/policy changes, monitoring resumption and each due monitored hourly
slot advance the latter. Before applying a result, the projector refreshes the
enrollment's obligations under the same database lock. A response received
before a newer due slot cannot complete it even when the oldest obligation
predates the response. Success requires coverage of every currently applicable
rule, with the original request prepared after that rule became applicable.

## Observation time and recovered evidence

The timestamp contract uses server receipt time, not device-reported clocks:

| Field | Meaning |
| --- | --- |
| `scheduled_at` | Intended dispatch time, including the independent hourly slot |
| `prepared_at` | Core's durable command preparation time |
| `dispatched_at` | First actual enqueue attempt, persisted before HTTP |
| `observed_at` | Trusted NanoMDM receipt time of the stored device result |
| `response_at` | First Core acceptance time, including webhook recovery |
| `processed_at` | Core's successful projection/retirement time |

Both authenticated webhooks and worker recovery read NanoMDM's canonical stored
result and its receipt time. Webhook arrival, a successful enqueue/nudge, and
projection retries never supply observation time. The first accepted result and
timestamp are immutable across duplicates, either delivery order and restarts,
even if a later NanoMDM write updates its own result timestamp.

The deployment pins [NanoMDM v0.9.0 storage](https://github.com/micromdm/nanomdm/blob/54b9eaf13b03e5f5b64965469964717347660fa5/storage/pgsql/queue.go).
Its `command_results.result` is TEXT; `updated_at` is **TIMESTAMP WITHOUT TIME
ZONE**, populated by CURRENT_TIMESTAMP/`now()` through the schema defaults and
update trigger. The upstream queue exposes it as `result_updated_at`. That
wall-clock value depends on the writer's PostgreSQL session timezone; the old
deployment did not guarantee UTC. It must not be interpreted as UTC by assumption.

The updated Compose writer DSN explicitly supplies `timezone=UTC`; mdm-init
also sets the NanoMDM runtime role's database-specific timezone default to UTC.
The filtered reader view normalizes `updated_at AT TIME ZONE 'UTC'` to a real
TIMESTAMPTZ named `result_observed_at`. Non-UTC **reader** sessions are supported;
non-UTC NanoMDM writers are not. An immutable `compliance_clock_started_at` marker
on the NanoMDM schema metadata identifies when this contract was installed.
Commands prepared before that marker have unknown provenance. Null/nonfinite
times, times preceding preparation by more than two seconds, and times more than
two seconds ahead of Core acceptance are unusable. Core stores no invented
`observed_at` for them. Keep the servers' clocks synchronized within this bound.

Current evidence must be no more than **15 minutes old at projection**, no more
than two seconds ahead, and at or after both due-obligation timestamps. This
bounded rule applies equally to webhook and recovered results. A command
scheduled long ago but actually executed and received recently remains usable
if its requested scope still covers current rules. The successful-check time
is the original observation time, never recovery time.

Older or untrusted results remain in bounded scan history with their real
trusted receipt time when available, separate from acceptance and processing.
They advance the durable source watermark but cannot update current presence,
clear a violation, reopen a resolved episode or assert a new installation.
The scheduler receives one coalesced fresh-check obligation. Aged evidence can
request it immediately; unknown timing backs off five minutes. Retirement and
the outstanding-command uniqueness constraint prevent repeated recovery from
creating a rescan loop or an offline backlog. The independent hourly slot stays
in place. Per-app sequence and observation ordering remain authoritative;
processing time and incident presentation timestamps never bypass them.

## Persistence and NanoMDM

Core's additive `ios_app_compliance_20260908` migration creates enrollment
scheduling state, scan source records and per-app evidence. The nullable device
epoch is introduced by Admin revision `d2e3f4a5b6c7`; Core initializes it and
changes it when a removed device reenrolls. Ordinary check-ins never rotate it.
The migration ledger remains serialized by the existing startup advisory lock.
The additive `ios_compliance_observation_time_20260909` migration adds nullable
scan `observed_at` and enrollment `required_at`, mirrored in Admin metadata.
Previously checked or due active enrollments request one new trustworthy check;
legacy `response_at` values are retained as Core acceptance history and never
backfilled into `observed_at`. Seeds, generations, app evidence, active incidents,
source watermarks and delivery receipts are preserved. The ledger applies this
delta once on both fresh installations and already migrated feature databases.

The original final CommandUUID, purpose `ios:AppCompliance`, scan scope,
fingerprint and timestamps commit together through the existing command
insertion primitive before any NanoMDM dispatch. Scan uniqueness and row locks
coordinate replicas. Accepted authenticated correlated results commit before
the webhook returns, then a bounded transactional projector applies them to the
existing ObserveIncident engine. Per-app/source sequence watermarks survive
pruning; late results cannot reopen resolved episodes or cover newly added rules.

Manual full inventory keeps its separate command purpose, rows and timestamp.
Filtered evidence never calls replaceInstalledApps or updates full inventory.
Normal successful scans create no activity events or teacher incidents.

NanoMDM v0.9.0's PostgreSQL queue rejects duplicate UUID INSERTs and has no
per-command removal API. A transport timeout therefore retains the same UUID.
Before retries, Core reads a narrow, read-only app-list result view:
`vidi_app_compliance_queue`. Existing pending work receives an MDM APNs nudge;
a stored authenticated result recovers a lost webhook using original
correlation. A remotely inactive command can be retired locally; local timeout
alone cannot retire remote work. Reenrollment clears NanoMDM's previous queue.
NotNow remains deferred; no missing response is evidence of tampering/removal.

Completed scan history is pruned in batches after thirty days. Active evidence,
watermarks, and current technical failure evidence remain. Core never depends
on old observation receipts to reject an already processed source.

## Alerts v2 and presentation

`ios_restricted_app_installed` is a wired teacher Warning with immediate
Attention, Confirmed=false, Tamper=false and no teacher push in detection-only
mode. An active remediation episode suppresses Attention until three explicit
management rejections; exhaustion queues one teacher push and restores Attention. Its stable key is
device + enrollment generation + bundle identifier. Two apps/devices remain
independent. Repeated positive scans update safe evidence without creating
another episode or notification.

Fresh absence covering the app resolves immediately through this type's
Stability=0. VPN/DNS/offline types retain their five-minute stability.
Reappearance after observed absence creates a new episode. Policy removal,
disablement or expiry closes with “restriction no longer applies”; enrollment
ending closes with “monitoring ended”. Teacher acknowledgement is review only.
The lifecycle does not call these transitions repaired VPN/DNS protection.

Schedule suppression, preferences and student mutes remain centralized in
Alerts v2. Mutes do not stop scanning. Delayed off-hours results retain evidence
and history without unsuppressed Attention. Reconsideration changes presentation
without restamping a cached installation as a new observation.

Teacher APIs expose only a typed app projection: bounded label, bundle ID,
observation times and resolution reason. The compliance view separately shows
unknown, never checked, no restrictions, limited visibility, unavailable and
overdue status. Existing incident_updated events drive scoped refetch; the
device panel also refreshes its exact source state every thirty seconds.

Technical failures use the existing mdm_pipeline_failure root. Manual inventory
success cannot recover the independent compliance purpose, nor can queuing a
retry. Explicit technical failure preventing currently required monitored
checks can establish impact; missing responses alone cannot establish an outage.
No policies, off-hours or deliberate bypass do not establish current impact.
HTTP 200/207 responses can explicitly report `push_error` after successfully
queueing the command. Initial enqueue and subsequent nudges retain the pending
UUID and record sticky, bounded technical-failure evidence. A successful nudge
does not erase it or complete a check; an accepted valid device result supersedes
the applicable failure. Late dispatcher writes are conditional on pending state,
so they cannot undo a fast terminal acknowledgement. Arbitrary upstream error
bodies are not copied into incident diagnostics.

System reconciliation groups failures by request type, then deduplicates devices
and ORs their current impact across failed purposes. `failed_devices` counts
distinct devices. All membership changes, final severity, lifecycle events and
delivery rows share one serialized transaction; WebSockets publish after commit.
An unchanged manual-inventory/compliance failure combination cannot manufacture
another escalation push. Genuine new incidents and Warning-to-Critical changes
retain their existing delivery behavior. Recovery of one purpose leaves another
continuing failed purpose active; all-purpose recovery retains normal stability.

## Deployment, secrets and rollback

1. Generate independent 32-byte key material through your deployment secret
   manager. Configure `IOS_COMPLIANCE_KEYS` as a JSON object mapping version
   names to standard-base64 AES keys, and `IOS_COMPLIANCE_ACTIVE_KEY` to the
   version used for encryption. Do not commit real values. No fallback key exists.
2. Keep old key versions available while any retained enrollment uses them.
   Missing active/retained versions fail startup; failed decryption pauses the
   affected enrollment with a safe diagnostic and bounded retries. Back up keys separately from
   encrypted database backups, with access limited to authorized operators.
3. Use the normal release `deploy/production/deploy.sh` path. It validates
   Compose, records the live Admin revision, pulls application images and runs
   the new Core image's `--compliance-preflight` before stopping any writers.
   The preflight reuses the worker's JSON/base64/32-byte AES key validation and
   exits before database initialization, telemetry or workers. It does not
   generate keys; operators must retain every existing key version (startup
   additionally checks versions referenced by retained enrollments).
4. After certificate preparation, the script stops Core and NanoMDM and waits
   for their containers to exit, ending the old PostgreSQL sessions. It starts
   Admin separately and waits for its Alembic upgrade and health gate, then
   runs the updated mdm-init to successful completion. Operator-issued stop
   commands are not required. This boundary also applies when the earlier
   feature view already exists: a role default cannot change an existing
   writer session's timezone. In NanoMDM's separate database, init appends the
   normalized timestamp and clock marker to the existing five-column filtered view; reruns preserve
   the marker. Reader permissions remain SELECT on that view and the existing
   `devices(id, identity_cert)` columns, with no raw commands/results/profiles,
   credentials or push-certificate access.
5. The script starts NanoMDM with the updated UTC writer DSN and waits for
   health before starting Core and waiting for its health. It then reconciles
   Admin, MDM, Core, DNS and proxy behind the complete application health gate,
   without rerunning initializers or recreating PostgreSQL.
   Core applies both compliance ledger entries before its worker starts.
   Existing enrollments initialize automatically in bounded batches. The
   Alerts v2 cutover flag, legacy fences and delivery tables remain intact.
6. Verify worker diagnostics, source progress and a small real-device cohort
   before broader rollout. No production commands are part of automated tests.

Ordinary developer views expose only the seed fingerprint. Reveal/regeneration
requires explicit prediction-risk confirmation and a separate authenticated
POST from an active non-impersonated developer session. Audit commits before
the sensitive response. Seeds and future times never enter ordinary APIs,
profiles, commands, WebSockets, audit metadata or logs. The reveal UI clears
the secret after sixty seconds, on navigation/close or on a developer-context
change. The route reuses Bearer authentication and the configured
`WS_ALLOWED_ORIGINS` browser origin allowlist; cookies alone cannot authorize
it. A dedicated actor-bound limiter permits six requests per minute with a
burst of three per Core replica. Successful audits explicitly record the result
without sensitive values.

Every later release/retry uses this same sequence. Shutdown allows 30 seconds;
Admin/MDM/Core/stack health and each initializer have 180-second limits (a
timed-out initializer is stopped explicitly). This is a bounded interruption,
not zero downtime: DNS-backed functionality can be affected while Core is down.

Rollback requires the previous release's Core image to carry
`io.vidi.compliance-deployment-contract=observation-v1`. This release-bundle
contract attests to immutable source observations, additive compliance/Alerts
state and the worker-free preflight; it must never be added to older binaries.
An absent/unavailable label, including on releases predating this deployment
fix, means manual recovery after a cutover failure. No semver guess or execution
of an unmarked image can establish compatibility. Deploy a corrected marked
release through the same script; do not bypass the check with plain Compose.

For a compatible previous release, rollback stops the cutover containers,
restores the captured Admin revision if needed, completes the **new** mdm-init
with writers stopped, then restores old application images with Admin, MDM,
Core and full health gates. It retains the updated Compose UTC DSN, role default,
clock marker, additive Core schema, keys, generations, source history and
delivery receipts. Admin's epoch downgrade is intentionally nondestructive.
If revision lookup/downgrade, initialization or rollback health fails, writers
remain stopped and `.deploy/recovery-required` identifies the interrupted
release. Keep all data and keys for manual recovery; never reset the marker,
clear queues or remove Alerts v2's cutover fences to make old code start.

## Automated verification

Use disposable test databases. From `services/core`, run:

```sh
go test ./...
go vet ./...
golangci-lint run --timeout=3m
go test . -run '^TestCompliancePreflightProcess$' -count=3
```

With `VIDI_TEST_POSTGRES_URL` set to a disposable PostgreSQL instance, also run:

```sh
go test -tags=integration ./internal/api -run '^Test(DNSLogPostgresActivityPersistence|EnrollPostgresHistoryPreserved|IncidentsPostgres.*)$' -count=1
go test -tags=integration ./internal/db -run '^TestIOSComplianceMigrationPostgres$' -count=1
```

These suites cover claims, replay ordering, trusted observation times, the
pinned NanoMDM schema/view, replica-safe migrations, APNs error handling and
incident impact aggregation. The fixture's source/license are recorded in
[`testdata/README.md`](../services/core/internal/api/testdata/README.md).

From `services/admin`, run the existing deployment/workflow/compliance checks:

```sh
python -m pytest tests/test_deployment_security.py tests/test_workflow_contract.py tests/test_ios_compliance_models.py tests/test_device_enrollment_state.py -q
```

From `dashboard`, run `npm run build`. From the repository root, run
`bash scripts/tests/deploy-rollback-rehearsal.sh` and
`bash scripts/tests/deploy-android-policy-rehearsal.sh`; use Git Bash on Windows.
The rehearsals exercise the actual deployment script with fake Docker, not a
production deployment. Plain PostgreSQL tests do not validate the complete
TimescaleDB Alembic chain.

Full TimescaleDB rollout/rollback, live APNs delivery, managed DNS and actual
iPad execution remain separate acceptance gates. Earlier implementation
verification did not perform those checks; passing the suites above must not be
recorded as real-device or production acceptance.

## Real-iPad acceptance (not performed by automated tests)

1. Use an existing unsupervised enrollment with no Vidi native app.
2. Check MDM baseline and managed DNS delivery/authentication independently.
3. Prohibit a known installed test application's exact iOS bundle ID.
4. Confirm its name appears in App compliance and teacher Attention.
5. Repeat a detection: no duplicate incident and no teacher push.
6. Remove the app; a fresh scoped absence resolves its incident immediately.
7. Reinstall; a fresh positive after resolution creates a new episode.
8. Check two prohibited apps independently.
9. Refresh full inventory and verify unrelated inventory rows remain intact.
10. Exercise offline/reconnect, policy edits while pending and monitoring hours.
11. Verify mute/teacher/ownership/impersonation behavior and audited developer
    secret reveal/regeneration. Normal responses contain no scheduling secrets.
12. Restart Core and confirm persistent seed fingerprint and hourly scheduling.

Real-device validation is required for execution/delivery behavior. These checks
must not be reported as passed until performed on an actual enrolled iPad.

## 1.5.0: prohibited App Store app remediation

The existing compliance worker and filtered app observations are the sole source
of new remediation episodes. Relay, broad cached inventory, APNs success and
connectivity are not installation evidence. Temporary blocks **never** uninstall
apps. There is no supervision, ADE, ASM or native-app requirement. Unsupervised
devices prompt the user to approve management; Vidi cannot silently force it.

Automatic takeover requires all of the following at the current enrollment:

- The effective inherited/device/student policy is `always_block`.
- A new exact **one-bundle** InstalledApplicationList confirms the app is present,
  reports `Installing=false` explicitly and `AppStoreVendable=true`.
- It is not `com.apple.*`, ad-hoc signed, beta-distributed or marketplace-distributed.
  Unknown or non-App-Store provenance remains detection only.
- Device Enrollment visibility, the active enrollment generation and the
  developer rollout gate are valid. Unknown/older unsupported OS versions fail
  closed; Vidi's supported profile enrollment uses iOS/iPadOS 16+.
- The episode and CommandUUID are still authoritative.

An additional exact confirmation is required before removal after management is
obtained. Confirmation expires **two minutes after NanoMDM's trusted receipt**;
Core acceptance, restarts and duplicate webhooks do not extend it. Expired,
undelivered commands are retired and reconfirmed. NanoMDM calls Core immediately
before handing off marked commands. Core revalidates policy, rollout, enrollment,
episode/UUID authority, fresh confirmation and any newer known absence. A denied
command is removed from the remote queue; a Core outage pauses delivery.

### Apple command contract

The implementation was checked against Apple's current official classic MDM
schemas, not declarative app management:

- [Installed Application List](https://github.com/apple/device-management/blob/release/mdm/commands/application.installed.list.yaml):
  `Identifiers` is a one-element string array; `Items` names the necessary fields.
  `ManagedAppsOnly` is omitted so unmanaged apps remain visible.
- [Install Application](https://github.com/apple/device-management/blob/release/mdm/commands/application.install.yaml):
  exact string `Identifier`, string `ChangeManagementState=Managed`, and
  dictionary `Attributes` containing boolean `Removable=false` (iOS 14+).
  **InstallAsManaged is macOS-only and is not emitted for iOS.** No manifest,
  iTunesStoreID, VPP assignment or install/update fallback is supplied.
- [Managed Application List](https://github.com/apple/device-management/blob/release/mdm/commands/application.managed.list.yaml):
  one-element `Identifiers`; an exact bundle's `Status=Managed` is positive
  management evidence. `Acknowledged`, `Queued` and `PromptingForManagement`
  alone are not evidence of management. Some Apple statuses are reported once;
  durable result recovery protects against a lost Core webhook.
- [Remove Application](https://github.com/apple/device-management/blob/release/mdm/commands/application.remove.yaml):
  exact string `Identifier`, only after management and a current policy check.
  A fresh exact absence check after acknowledgement confirms completion.

**Unavoidable device-side race:** classic InstallApplication has no atomic
“only if still installed” precondition. Fresh confirmation and delivery-time
authorization cannot eliminate an uninstall between confirmation/handoff and
Apple's execution. A disappearance known before handoff cancels the command.
Post-handoff `ManagedButUninstalled` or disappearance before removal stops the
workflow for review, records `app_disappeared_after_handoff`, consumes no rejection
allowance and starts no automatic retry cycle. App Store behavior if the app
vanishes in that final interval must be verified on the first physical iPad
canary. No claim is made that Identifier-only takeover cannot reinstall an app
in that device-side race.

### Episodes and retries

`ios_app_remediations` stores an immutable episode identity, device, generation,
bundle, lifecycle state, rejection history, exhaustion flag, manual-attempt flag,
retry deadline, confirmation timestamp and command links. The command ledger
retains preparation, dispatch, delivery, processing and retirement timestamps.
One partial unique index permits only one unfinished episode per
device/generation/bundle. Device/episode row locks serialize workers, delivery
checks, results and manual requests. Runtime writes serialize against delivery.

The main path is confirming → confirmed → management requested → awaiting user
(if needed) → managed → fresh removal confirmation → removal requested →
verifying removal → removed. Only a matching authoritative command may advance
it. Accepted results and state changes commit together; duplicate and old
generation responses cannot advance another episode. Removed devices and
reenrollment cancel the old episode. An ambiguous transport outcome retains the
same UUID. No elapsed timeout is interpreted as rejection or approval.

Only Apple's explicit **ManagementRejected** consumes rejection allowance:

| Rejection | Action |
| --- | --- |
| First | Dashboard only; retry after 10 wall-clock minutes |
| Second | Dashboard only; retry after 1 wall-clock hour |
| Third | Exhaust automatic attempts; Attention and one teacher push; offer Retry removal |

Retries use wall-clock time even outside monitored school hours. Every retry
rechecks current eligibility and performs another exact-bundle confirmation.
Offline devices, missing answers, APNs/network errors, restarts, NotNow and
pending commands do not increment the counter. NotNow on takeover/removal retires
that command and requires fresh confirmation before another delivery. Failed Apple outcomes stop for review; pending or unknown management never
authorizes removal or another prompt.

The protected teacher Retry removal endpoint starts one manually requested
attempt after exhaustion, with the same eligibility/confirmation checks. It
preserves the rejection count and exhausted flag. A further explicit rejection
increments history without opening another automatic cycle or sending another
exhaustion notification. Concurrent requests admit one manual attempt.

The existing `ios_restricted_app_installed` incident carries the remediation
projection. Active remediation shows dashboard state without Attention for the
first two rejections. Exhaustion raises Attention (without school-hours delay)
and queues an Alerts v2 delivery once per episode. Existing ownership, push-token
retry/deduplication and mute presentation conventions continue to apply. FCM
provider acceptance followed by a database failure still has the existing
at-least-once delivery limitation; stable notification tags collapse that window.

Policy removal cancels future action in the policy-edit transaction and is checked
again at delivery. An already-present Apple prompt is left alone. Late approval
cannot authorize removal after `always_block` ends. If the app has become managed,
v1 leaves it managed; it does not automatically relinquish management. A canceled
prompted episode is not recreated for the same continuously observed installation
just because the teacher re-adds the rule. Successful removal completes its
episode. A later filtered detection of reinstallation creates a new episode with
rejection_count=0; the old completed row is preserved.

Device Blackbox records bounded transitions and command IDs, not raw MDM payloads.
Unknown Apple status text is normalized before projection. Ordinary worker passes
do not produce events.

### Runtime rollout and first-device canary

The existing `system_settings` table holds `ios_app_remediation` as JSON string
`"enabled"` or `"disabled"`; a missing value means **disabled**. Per-device
`ios_app_remediation_devices.runtime_override` is `inherit`, `enabled` or
`disabled`. An explicit device override wins, allowing one canary while the
global default remains disabled. Teachers receive read-only effective status.
Only a non-impersonated developer can change rollout through authenticated APIs:

- GET/PUT `/api/teacher/ios-app-remediation`, body `{"value":"disabled"}` or `{"value":"enabled"}`.
- GET/PUT `/api/teacher/devices/{id}/ios/remediation-setting`, body `{"value":"inherit"}`, `{"value":"enabled"}` or `{"value":"disabled"}`.
- Teacher POST `/api/teacher/devices/{id}/ios/remediations/{episode}/retry` is ownership-scoped and does not change rollout.

Developers can also use **Device Detail → App compliance → iOS App Remediation**
to edit the global rollout and this device's override with separate Save buttons.
The controls are hidden from teachers and while impersonating any account.
Explicitly enabling global rollout or a device override requires confirmation;
disabling or selecting inherit does not. The panel reloads both settings and
compliance after saving and displays the last backend-confirmed global, override
and effective values separately from unsaved selections.

Deploying/enabling is outside this implementation task. Any eventual rollout must
upgrade Core, the pinned NanoMDM image (delivery adapter), and mdm-init (scoped
result reader) together before enabling a canary. An old NanoMDM image cannot
perform the new delivery authorization. Keep the global gate disabled. Enable
only the physical test device and verify: exact payloads with safe tooling,
unsupervised prompts and acceptance, three explicit rejections and their timing,
one teacher push, manual retry retaining exhaustion, offline/NotNow recovery,
unblock while prompting, expiry while queued, reenrollment, removal confirmation,
reinstall creating a new episode, and disappearance immediately before/after
handoff. Verify non-removability after consent and that unblocking leaves a
managed app managed. These physical behaviors are not proven by server tests.
Do not enable beyond the test device until the observed Apple behavior is accepted.
