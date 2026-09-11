# Developer dashboard operations plan

Status: implementation in progress on `codex/dev-operations`. Repository baseline:
`eac9304`; last refreshed from `origin/master` on 2026-09-11. The approved scope
below remains the completion contract. Production hosts and external accounts
were not inspected; local implementation does not establish production readiness.

Paused at the user's request on 2026-09-11 and saved as a local checkpoint.
Resume from the current changes; do not restart the implementation or reintroduce
GitHub integration. No push or deployment is authorized.

Scope update, 2026-09-11: the user excluded GitHub integration. Do not add a
GitHub App connection, credentials, workflow polling, dashboard dispatch or
provider approval tracking. Release publication and deployment orchestration
remain in the existing GitHub workflow. Host-observed release history and bounded
executor recovery remain in scope, along with the other operations and transfers.

## Progress as of 2026-09-11

- Student transfers and source-teacher purge protections are implemented. Admin
  transfer/lifecycle PostgreSQL tests and workflow contracts passed (30 selected
  checks), including real migration upgrade, downgrade and re-upgrade preserving
  the transfer ledger. Core API/database integration suites passed against
  disposable PostgreSQL. Broader enrollment races and device delivery acceptance
  still remain.
- The complete Admin regression suite passes 371 tests with PostgreSQL integration
  enabled. The Windows image-tag fixture mocks Linux-only receipt tools; actual
  receipt parsing, permissions and failure handling are exercised separately in
  disposable Linux rehearsals.
- The independent management service, password/passkey access, host identities,
  durable receipts, typed executor actions, shared host locks, configuration
  recovery, bounded diagnostics, resource retention and outage monitoring exist.
  The Operations package passes 29 tests, including invalid resource rejection,
  interrupted configuration recovery and preservation of unknown-operation
  evidence after reconciliation. A fresh browser exercised sign-in, virtual
  passkey enrollment and EN/TR recovery screens with a stale production token
  stored, without production API requests. Physical keys and deployed hosts
  remain unverified.
- Dashboard build passed 292 tests, including exact student-transfer retry and
  missing/failed/overdue restore evidence. Desktop and 375px mobile light/dark
  recovery screens were browser-checked and visually inspected.
  Linux deployment rollback rehearsals passed 30 scenarios; shared-lock checks
  and Android metadata preservation checks also passed.
- Backup snapshot inventory, persistent verifier receipts and dashboard restore
  evidence are implemented. The full signed physical backup and isolated
  PostgreSQL restore acceptance test passed in disposable Docker, including exact
  restore reporting and inventory checks. Linux shell rehearsals passed for
  verifier success, failed image pull, invalid report and failed cleanup, keeping
  the prior successful receipt. ShellCheck passed for the new verifier and
  management deployment scripts. CI and release verification include these checks.
- Host release history and executor recovery controls, full settings and credential
  workflows, TLS/APNs inventory, host updates/reboot, runner lifecycle and the
  complete operating drill still require substantial work. The full plan is
  not complete. No changes have been pushed or deployed.

- Release-bundle staging is implemented: uploads enter a run-specific incoming
  directory, archives have an exact file allowlist and verified hashes, and one
  active-bundle pointer switches under the shared operation and deployment locks.
  Six Linux bundle tests passed, covering altered archives, real lock contention,
  interrupted bootstrap/resumption, runtime file permissions and failure handling.
  The existing 21 deployment rollback/order scenarios still pass. Docker Compose
  v2 confirmed relative bind mounts remain rooted at the runtime directory when
  the Compose file is a bundle symlink. Python 3 is now a provisioning requirement.
- Existing-installation deployments now require a new encrypted, signed physical
  backup and verified upload before stopping writers. Bounded receipts validate
  the exact snapshot, active release, captured schema and freshness within the
  deployment attempt. Missing, failed, mismatched or stale evidence blocks cutover;
  first provisioning is exempt only after checking that the database is empty.
  The full backup/isolated-restore Docker acceptance test passed again with actual
  upload receipts and no success receipt from an interrupted upload.
- Bundle-activated automatic rollback now verifies the preceding runtime files
  and switches them before starting previous images, while preserving use of the
  new database initializer. Thirty Linux deployment scenarios passed, including
  backup failures, different previous/current Compose files and a damaged rollback
  bundle. Ten archive/lock/backup-receipt checks passed in Linux; 78 selected Admin
  deployment, workflow and Android contracts passed. No production contact occurred.

- The GitHub App backend, release-status UI, provider polling and associated tests
  were removed at the user's request. No GitHub credentials were configured and no
  workflows were dispatched. This exclusion does not remove the existing release
  pipeline or its backup, locking and rollback safeguards.
  Removal validation passed: 29 Operations tests and the dashboard production
  build, including all 292 dashboard tests.

The latest checkpoint adds host-observed release/backup history, bounded retention
with a separate last-success receipt, and a guarded local bundle reconciliation
command. Interrupted attempts remain explicit in history; recovery validates saved
files and reruns ordered deployment gates without guessing an older schema target.
The executor adopts the shared operation lock and includes bundle/attempt state in
confirmation revisions. The EN/TR Releases & recovery screen is implemented.

Checkpoint validation: 34 Operations tests passed; 15 Linux bundle/backup-receipt
tests and the existing 30 Linux deployment scenarios passed. Python compilation
and tracked-file whitespace checks passed. Four Ruff SIM117 style findings remain
in the new bundle tests. The dashboard production build passed, including the new
release-view tests. Two additional real-deployment recovery scenarios were added
after the last Linux run; their validation and browser verification of the release
screen remain pending at this pause.

Resume with these checks before adding more scope. Review the new failed-recovery
scenario's expected diagnostic text, executor configuration-restore behavior during
an interrupted release, and durable request retries after the browser is closed.
Compatible explicit rollback remains unfinished. Artifact verification and pinned
image identities remain release-pipeline work; archive
checksums alone do not establish external artifact provenance. Keep publication and
provider approvals in the existing workflow, without dashboard GitHub integration.

## Outcome

After initial provisioning, the developer can diagnose, maintain, configure,
and recover Vidi through the developer dashboard. Releases use the existing
GitHub workflow, as requested in the scope update above. Normal operation and
recoverable service failures require no interactive server login. Scheduled
maintenance runs automatically and reports its result; the dashboard is where
the operator investigates exceptions and requests bounded actions.

Direct server/provider recovery remains for host loss, storage corruption,
compromise, loss of all administrative credentials, or loss of both production
and the independent management path. An individual application crash, expired
certificate, failed release, or exhausted application database pool must not
become an SSH-only incident.

Third-party ownership steps can still require Apple, Google, GitHub, DNS, or cloud
provider approval. Expose their status and a precise handoff in the dashboard;
do not describe a provider-required approval as something Vidi can automate away.

## Current coverage and required additions

| Area | Original repository baseline | Approved scope |
| --- | --- | --- |
| People and device administration | Teachers, impersonation, students, tokens, policy controls, device diagnostics and recovery; student ownership currently uses `users.created_by` | Add developer-controlled dev-to-teacher and teacher-to-teacher student transfers; reuse existing screens and preserve device/history continuity and ownership boundaries |
| Developer access | Account and passkey APIs; startup seeds the developer from `DEV_PASSWORD` | Fix credential lifecycle so an intentional dashboard password change survives restart; add session revocation and independently enrolled recovery access |
| System overview | Metrics page has DNS cache and application counters; System Alerts has some infrastructure signals | Service/host health, freshness, dependencies, resource trends, release/configuration drift, and actionable summaries |
| Logs and diagnostics | Service logs and deployment diagnostics exist outside the dashboard | Bounded, redacted log search; operation history; downloadable diagnostic bundles; links between failures and their evidence |
| Releases | Tagged GitHub pipeline, deployment lock, migration/preflight gates, compatible automatic rollback, public smoke checks | Host-observed release/bundle history and bounded executor recovery with durable progress; publication/deployment requests and provider status stay in GitHub |
| Configuration | Runtime `.env`, mounted files, and GitHub Variables/Secrets; Android minimum version already editable | Typed settings, effective-versus-pending values, dependency validation, atomic apply, credential replacement and rotation workflows |
| Certificates and integrations | TLS sync/renewal scripts; APNs installation and topic activation are documented manual steps | Expiry/renewal history, TLS repair, APNs upload/renewal/activation, Firebase/R2/GHCR/DNS configuration checks |
| Backups | Dev status and manual backup queue, scheduled production worker, separate verifier scripts | Snapshot history, verifier heartbeat and last successful restore test, request verification, repair scheduling, recovery readiness |
| Database | Bounded pools, deploy capacity gate and new `database_degraded` monitor | Capacity chart and per-service usage, slow/blocked transaction metadata, storage/retention health and guided bounded remediation |
| Maintenance | Application maintenance mode and Apple DNS diagnostics | Coordinated maintenance windows, timer health/repair, host security updates, planned reboot and return-to-service checks |
| CI runners | Disk-pressure watchdog, safe cleanup, active-job interlock and incident ingestion | Expected-host registry, missing heartbeat detection, job/queue status, run diagnostics, guarded maintenance and lifecycle management |
| Notifications | Alerts v2 and developer push; many system catalog entries lack producers | Wire supported signals with evidence; independent outage detection and delivery when production DB/Core/FCM cannot report |

The metrics endpoint currently substitutes empty DNS counters after a failed
upstream request. Replace this with an explicit unavailable/stale result before
using those counters as operational health. The general Alerts guide also still
lists database probes among unwired signals; reconcile that documentation with
the newly added database capacity monitor.

## Dashboard organization

Keep the existing application screens. Group infrastructure work under a compact
developer-only **Operations** area:

- **Overview:** what needs attention, affected services, latest observations,
  current release, capacity, backup readiness, certificates and recent operations.
- **Services & logs:** service details, host resources, dependencies, bounded
  logs, diagnostics, and supported restart/recovery actions.
- **Releases:** host-observed release/bundle identity, local deployment receipts,
  recovery readiness and compatible executor recovery. GitHub workflow status and
  publication controls are excluded.
- **Configuration:** application settings, integration credentials, certificates,
  pending changes, validation results and apply history.
- **Backups:** extend the existing page with snapshot and isolated verification
  history, scheduling, and recovery readiness.
- **Infrastructure:** database diagnostics, production host maintenance, runners,
  timers and the health of the management service itself.

System Alerts remains the incident inbox. Operation history is accessible from
every affected resource. Each action shows its target and expected interruption,
then its real state and result. Use the existing English/Turkish translations,
confirmation patterns, accessibility, responsive layout and shared chart pieces.

## Execution architecture

### Independent management service

Deploy a small management service and recovery version of the Operations UI on
an independently provisioned host and origin. It must not require production
Admin, Core, PostgreSQL, nginx, or production TLS to serve status or authorize
recovery. The main developer dashboard presents the same operations and links
to that recovery origin when production is unavailable.

The management service owns a durable operation store, host registry, recent
sanitized observations, audit history and provider integrations. Define bounded
retention and disk limits; back up its configuration and identity state separately.
Monitor its own heartbeat, certificate, disk and backups from an external probe.

The recovery origin has its own explicitly enrolled developer credentials and
revocation controls. Passkeys must be enrolled for that origin; production
passkeys are not silently portable. Independent access must work in a fresh
browser with production stopped, without accepting expired production JWTs or
depending on a cached production session. Bootstrap and test offline recovery
material before enabling remote mutations.

### Host executor

Install a versioned systemd executor on production, each registered runner, and
the verifier. Prefer outbound authenticated connections to the management service.
Each host gets a separate revocable identity and an explicit capability list.
The executor accepts typed operations bound to a host, expiry, expected release/
configuration revision and unique operation ID; it validates them locally again.

Reuse existing deployment, certificate, backup, and runner scripts. Add narrow
adapters and missing contracts instead of reimplementing their behavior in HTTP
handlers. Admin/Core and the dashboard never receive a Docker socket, systemd
access, arbitrary shell execution, arbitrary SQL, or arbitrary filesystem paths.
The privileged executor remains a sensitive component and needs isolated
credentials, bounded output, a small action allowlist and an upgrade/rollback path.

The backup queue is a useful precedent, but its production-DB-backed audit events
cannot be the only queue for recovery. Keep `/api/dev/backups` compatible while
migrating requests into the shared operation lifecycle; ensure scheduled and
manual backups still use the same execution lock.

### Operation contracts

- Lifecycle: requested, queued, blocked with a reason, running, succeeded,
  failed, cancelled before execution, or outcome unknown pending reconciliation.
- Record actor, target, action, validated non-secret arguments, expected state,
  timestamps, heartbeat, progress stages, sanitized result and correlation ID.
- Require server-side developer authorization and preserve the real actor during
  impersonation. Operations must never acquire authority from the impersonated
  teacher. Require fresh authentication for credential changes and disruptive
  actions; show a concrete impact summary before execution.
- Use transactional admission, idempotency keys, expiring requests and durable
  executor receipts. A network timeout is not permission to execute a second
  restart/deployment. Reconcile observed state after executor restart or lost ACK.
- Coordinate deploy, certificate synchronization, configuration apply, database
  maintenance and backup operations through a documented lock compatibility
  matrix. Preserve existing deployment and runner lock identities. Avoid nested
  lock deadlocks; do not interrupt a runner Docker prune merely on client timeout.
- Permit cancellation only at defined safe boundaries. Once writer cutover
  starts, complete or recover through the deployment procedure.
- Transport secrets in a separate protected payload, never ordinary operation
  arguments/audit details. Logs, errors and exports are redacted and size-limited;
  credential APIs expose presence, validity and replacement history, not readback.

## Functional work packages

### Student transfers

Add a developer-only **Transfer student** action on student details, also reachable
from the teacher's student list. Support both requested directions: a student
currently assigned to the developer can move to an active teacher, and a student
assigned to one teacher can move to another active teacher. The developer selects
the destination from all eligible teachers; ordinary teachers cannot initiate a
transfer. Display the current owner in the developer student list and details.

The confirmation shows the student, current owner, destination, enrolled-device
count and any effective-policy changes. Preserve the student ID, account state,
devices, Android/iOS enrollment identities, monitoring history, schedules and
student-specific data. Transfer does not require reinstalling an app, reenrolling
a device, reactivating a disabled account, or resetting protection. Allow transfers
away from disabled source teachers; reject an inactive destination, non-teacher
destination, same-owner request or source ownership changed since preview.

Define these ownership rules before implementation:

- **Access:** at commit the destination gains access to the student's existing
  records and the previous teacher loses access to student/device detail, history,
  tokens, policies, exports and actions. Developer access remains. Revalidate
  ownership on API requests, live subscriptions and notification dispatch; clear
  stale list/detail state and stop sending updates to the former teacher.
- **Policies:** student/device-specific teacher rules move with the student and
  become manageable by the destination, retaining their original authorship in
  audit history. Explicit developer overrides remain developer overrides, including
  on dev-to-teacher transfers. Source teacher-wide defaults cease to apply;
  destination defaults take effect. Preview the resulting effective policy and
  resolve rule uniqueness conflicts explicitly rather than silently dropping rules.
  Refresh server policy caches/revisions and device delivery; show offline-device
  reconciliation as pending, not as immediate confirmed enforcement.
- **Groups:** remove membership in the source teacher's cosmetic groups. Offer
  an optional destination-owned group; otherwise the student starts ungrouped.
  Never move or expose a source group containing unrelated students.
- **Enrollment:** expire unused enrollment capabilities, including reserved but
  unconsumed profiles, in the transfer transaction so previously shared links
  cannot enroll afterward. Preserve consumed enrollment records and active device
  identities. The destination can issue new tokens. Serialize token consumption
  against transfer so a racing enrollment has one consistent outcome.
- **Incidents and pending work:** preserve incident and device history, recalculate
  current audience and shared-incident membership, and suppress unsent deliveries
  to the former teacher. Preserve historical actor/recipient audit facts. Recheck
  ownership for pending approvals and undispatched teacher actions; invalidate
  obsolete authorization without replaying commands already sent to a device.
  An already delivered notification cannot be recalled; its links must still deny
  subsequent access by the former teacher.
- **Teacher deletion:** purging the source teacher after transfer must not delete
  the transferred student's policies, enrollment records or device data through
  creator foreign keys. Audit those cascades and separate operational ownership
  from historical authorship where needed. `users.created_by` currently acts as
  the student owner; preserve the original creator in durable audit evidence.

Implement transfer as a dedicated Admin API transaction, with a proposed
`POST /api/dev/students/{student_id}/transfer` accepting the destination and
expected current owner plus an idempotency key. Lock/recheck source, destination,
student and affected rows in an order compatible with teacher purge and device
lifecycle operations. All ownership-sensitive writers must participate in the
same serialization or perform an equivalent conditional ownership check; a lock
in the transfer handler alone does not protect against a stale teacher request.
Commit the transfer audit event and durable reconciliation work with the ownership
change. Record developer actor, student, old/new owners, time and policy decisions.
Failed admission leaves ownership unchanged; retries must not duplicate effects.

This is application administration and can ship independently before the host
management phases. It uses the normal Admin/Core services, not the privileged
host executor. Acceptance covers both transfer directions, enrolled Android and
iOS devices, preserved history/schedules/overrides, destination policy inheritance,
expired old tokens, old-teacher API/WebSocket/notification exclusion, duplicate
requests, enrollment/edit/purge races, and purging the source teacher afterward.

### 1. Health, logs and diagnosis

Collect production CPU, memory, swap, disk bytes/inodes, Docker disk usage,
container resource limits, OOM/restart evidence, timer state and executor version.
Track Admin/Core/DNS/NanoMDM/PostgreSQL/proxy separately, including the difference
between a running container, a passing health probe and a passing external check.
Retain sample timestamps; missing, stale or invalid data never becomes a zero
counter or green status. Start with 24 hours of detailed samples and 30 days of
aggregates, with enforced storage caps.

Provide service/time/severity/request-ID filters, paginated logs, a bounded live
tail, and redacted export. Database views show connection counts by application,
pool budget/headroom, lock waits, idle transaction age, database/table sizes and
retention job outcomes without exposing raw query text or student payloads.

Database remediation starts with cancelling a specifically identified blocking
query after rechecking its backend identity and showing its effect. Session
termination requires a separate impact review and excludes migrations, backups
and recovery sessions. Retention/compression repair and pool-budget changes use
named, validated procedures; never offer a query console, bulk session kill, or
automatic connection-ceiling increase. Database restart is planned maintenance
with writer coordination and post-restart checks.

Wire positive service failure, capacity, stale worker, failed timer, queue age,
certificate expiry and integration-failure evidence into Alerts v2 with recovery
conditions and deduplication. An external probe reports complete application,
database and management-path outages through a separately configured delivery
channel. FCM acceptance and queued MDM commands remain distinct from device success.

### 2. Service and host maintenance

Offer diagnostics, an allowlisted service restart, current-release reconciliation,
timer repair and certificate synchronization. Classify restart actions: a proxy
reload differs from a Core restart; Admin startup can run migrations, and MDM/Core
writer operations must follow the existing ordering and compatibility gates.
No generic "restart everything" implementation may bypass `deploy.sh`.

Add automatic security-maintenance scheduling, update availability, reboot-required
status and an explicit planned reboot flow. Verify a fresh backup, record impact,
drain work where applicable, execute the supported host procedure, and verify
return to service through the independent executor and public probes. Database
image/major-version upgrades require a separate rehearsed migration workflow;
they are not ordinary application or unattended package updates.

Runner controls reuse the current job interlock and exact cleanup allowlist.
Add registered-host inventory, missing-report alerts, safe idle cleanup, drain,
restart and managed executor/watchdog updates. Runner registration/retirement
must account for every runner sharing the Docker daemon. Never prune volumes,
delete workspaces, or generalize runner cleanup to the production host.

### 3. Releases and rollback

Do not integrate the dashboard or management service with GitHub. Source review,
build/publication, deployment requests, workflow retries and environment approvals
remain in the existing GitHub workflow. No GitHub App setup or credentials are
required by the operations dashboard.

Show release tag, commit, image identity, verification state, bundle and local
deployment receipts from host observations. Expose bounded recovery through the
executor, including reconciliation and compatible rollback using locally available
verified bundles. Missing evidence stays unavailable; host observations do not
claim that a provider workflow or Android publication succeeded.

Keep protected GitHub environments, artifact/signature checks, backup requirement,
database capacity gate, compliance preflight, ordered cutover and public smoke
checks in the release pipeline.
CI deployment and executor-initiated maintenance must share host serialization.

Rollback lists only proven compatible releases and uses the matching verified
bundle plus the existing safe migration/rollback procedure. An incompatible
rollback explains the block and identifies when a corrected release must be
deployed through the existing workflow. Preserve `.deploy/recovery-required` evidence. Distinguish
server deployment, Play publication, Android latest finalization and minimum
version policy; an Android downgrade is never offered as server rollback.

### 4. Settings, secrets and certificates

Create a typed configuration inventory covering every shipped runtime setting
and mounted credential. Each item declares its owner, validation, secrecy,
restart requirement, dependencies, and whether it is live-editable, staged for
deployment, provider-managed, or part of disaster recovery. Display effective
values and pending changes separately; show masked metadata for secrets.

Keep runtime server values, GitHub Actions Variables, public Firebase web config,
and private credentials distinct. For changes, validate a candidate, check
cross-service constraints, write atomically with correct ownership, apply through
the appropriate lifecycle, health-check, and retain a recoverable previous version.
Do not offer a raw `.env` editor or export of production secrets.
GitHub Actions Variables/Secrets remain provider-managed, with documentation and
handoff only; the dashboard does not read or write them through GitHub APIs.

Support Firebase credential replacement, R2/GHCR authentication updates, runner
reporting-key rotation, and paired internal-key changes. Rotate iOS compliance
keys by adding versions and retaining required old material; never regenerate
the CA or remove retained keys through a generic reset button. JWT/database-key
rotation must preview session/connection effects and update all consumers.

TLS controls show both public domains, origin certificate coverage, signer
readiness, expiry, last renewal and sync result; support renewal and the existing
validated sync/reload hook. APNs controls validate certificate/key match, topic
continuity and expiry, upload to NanoMDM privately, and coordinate topic activation
through a controlled Core deployment. Apple-issued renewal material remains an
external input. Domain/RP-origin changes need an explicit migration flow, including
the effect on passkeys and enrolled clients.

For DNS category updates, surface the existing pinned-manifest update workflow,
review state and deployed dataset version. Apply new datasets through the verified
image/release path, preserving size limits and review of unusually large changes.

### 5. Backup verification and recovery readiness

Extend Backups with exact signed snapshot IDs, release/configuration metadata,
size, backup failures, and distinct evidence for upload verification versus an
isolated restore test. Add verifier identity/heartbeat, last restored snapshot,
schema/data validation result, duration and schedule. Request a verifier run
from the dashboard; the verifier retains its read-only object credentials and
decryption identity, and production receives neither.

Expose backup/verifier schedule repair and configuration checks. Changing the
backup interval or retention contract requires explicit validation and contract
updates; immutable R2 locks are not presented as freely editable cleanup controls.

Keep in-place production restore outside routine Operations, consistent with
the current backup contract. Show a recovery readiness checklist and export a
non-secret recovery manifest/runbook. Run isolated replacement-host rehearsals
from the independent interface. Actual destructive restore or replacement-host
cutover remains the catastrophic recovery path and requires explicit snapshot,
target, data-loss interval and cutover approval.

## Delivery sequence and acceptance gates

| Phase | Deliverable | Completion evidence |
| --- | --- | --- |
| A | Student transfer in existing developer student/teacher screens; independent application workstream | Dev-to-teacher and teacher-to-teacher moves preserve devices/history, update policy ownership, revoke old-teacher access and withstand source-teacher purge |
| 1 | Typed capability inventory, operation contracts, management service and executor bootstrap, independent authentication | Fresh-browser recovery sign-in and host diagnostics work with production Admin/Core/PostgreSQL/proxy stopped; unsupported commands, replay and unauthorized roles are rejected |
| 2 | Overview, resources, database diagnostics, logs, operation history, independent outage notifications | Missing probes never show healthy; secrets are absent from exports; a production DB outage is detected outside the stack |
| 3 | Guarded service/timer/certificate actions, shared serialization, backup adapter | Concurrent requests do not duplicate execution; executor/network failures reconcile; a recoverable service outage is fixed without a terminal |
| 4 | Host release/bundle history, interrupted deployment reconciliation and compatible executor recovery | Rehearsed failed deploy and recovery preserve data, required schema/keys and Android metadata; host progress survives loss of the main panel without GitHub integration |
| 5 | Typed configuration, developer credential lifecycle, integration rotation, TLS/APNs workflows | Invalid changes fail before apply; previous usable state is recoverable; no secret readback; dashboard credentials survive restart |
| 6 | Backup/verifier reporting and requests, runner lifecycle, scheduled host maintenance, dataset update visibility | Restore drill passes in isolation; busy runner cleanup is deferred; planned reboot returns healthy; renewal and worker failures have dashboard recovery |
| 7 | Migration of all runbooks and end-to-end operations acceptance | Every recurring procedure maps to automation or a tested dashboard flow; remaining server-only procedures are explicitly catastrophic recovery |

Phases 1 and 2 establish the shared foundation. Mutations in phases 3 through 6
depend on it; phase 7 is required before claiming the no-routine-SSH outcome.
Each phase can ship separately, but a read-only health page alone is not completion.
Workstream A can ship first and is included in final dashboard acceptance.

Use an isolated worktree for implementation if concurrent work appears. Extend
existing Admin, Core, shell/deployment and dashboard tests where the contracts
live. Run the dashboard production build and browser-check mobile/desktop,
light/dark and keyboard flows. Exercise concurrency, request replay, revoked
credentials, stale observations, executor crash, unavailable DB, failed certificate
apply, deploy interruption and secret redaction in integration tests. Run Linux
systemd/Docker rehearsals on disposable hosts; Windows unit tests cannot establish
that those operational flows work. Keep code checks, staging rehearsals and real
production verification reported separately.

## Provisioning and completion boundary

The initial rollout must provision the management host, trusted host identities,
executor services, recovery credentials, verifier reporting
and independent notification route. Package this as versioned provisioning and
upgrade automation, with a dashboard capability check showing what is absent.
Do not make operators repeatedly install scripts or edit host files after setup.
Management-service upgrades need independent rollback, so it cannot disable its
only recovery mechanism during an update.

Before implementation, choose the management host/origin, infrastructure provider
and independent notification destination. Those details are not available from
the repository; they do not block implementing the capability model and local
rehearsals, but they do block production activation and the final no-SSH claim.

Acceptance is a recorded operating drill: detect a service failure, inspect its
logs, recover it, deploy and recover a failed release, rotate a routine credential,
renew/sync TLS, request and verify a backup, maintain an idle runner, and reboot
the host from the dashboard. Repeat critical recovery with the main panel down.
No interactive server command may be needed for any of those scenarios.

## Repository evidence

- [Dashboard routes](../dashboard/src/router.ts), [metrics endpoint](../services/admin/app/routers/dev.py), [metrics view](../dashboard/src/views/MetricsView.vue).
- [Developer authorization](../services/admin/app/core/permissions.py), [account startup](../services/admin/app/main.py), [maintenance UI](../dashboard/src/views/MaintenanceView.vue).
- [Student administration](../services/admin/app/routers/teacher_students.py), [token ownership](../services/admin/app/routers/teacher_tokens.py), [teacher purge](../services/admin/app/core/teacher_lifecycle.py), [student groups](../services/admin/app/models/student_group.py).
- [Backup API](../services/admin/app/routers/dev_backups.py), [backup and recovery](backup-recovery.md).
- [Production deployment](production-deployment.md), [release workflow](../.github/workflows/release.yml), [deployment script](../deploy/production/deploy.sh).
- [Database capacity](database-capacity.md), [database monitor](../services/core/internal/api/database_capacity.go), [Alerts v2](alerts-v2.md).
- [Proxy certificates](proxy-certificates.md), [runner maintenance](runner-maintenance.md), [runtime configuration template](.env.example).
- [Operations contracts](contracts-operations.md), [category update workflow](../.github/workflows/category-data-update.yml).
