# Developer dashboard operations plan

Status: implementation and local acceptance for the reduced scope are complete
on `codex/dev-operations`. This completion checkpoint updates draft PR #40. See
[acceptance and production setup](operations-acceptance.md) for the final evidence,
test-host restoration and activation prerequisites. Repository baseline:
`cd1c5e0`; branch last refreshed
from origin on 2026-09-13. Production readiness remains a separate setup and
activation check. The entries below retain the scope decisions and earlier
milestone history; their older remaining-work statements are superseded here.

The subsequent PR audit identified seven defects in proxy login limits, concurrent
passkey enrollment, maintenance receipt resolution, notification identity, iOS
device enrichment, transferred access alerts and interrupted first deployments.
Their fixes and regression evidence are recorded in the acceptance document.
Initial deployment recovery retains its original empty-database checkpoint and
requires a verified physical backup of any partial initialization before retrying.

The initial checkpoint is commit `8e986ad`, published as draft PR #40 at the user's
request. Implementation resumed on 2026-09-11. Continue on this branch without
reintroducing GitHub integration. On 2026-09-12 the user explicitly requested
stopping for the day and updating existing draft PR #40 with the current changes.
That checkpoint request supersedes the earlier condition to wait for complete
Ubuntu validation before updating the PR. Keep the PR in draft with incomplete
acceptance documented. Merging and deployment remain unauthorized.
The earlier checkpoint is published as `4643b83`. The user subsequently requested
another update to existing draft PR #40 after the current work finishes. This
checkpoint includes the completed log search, timer repair, native Ubuntu
maintenance acceptance, transfer concurrency checks and background-work alerts
described below. That request authorizes publishing this checkpoint to the existing
branch. Keep the PR in draft; merging and deployment remain unauthorized.
That checkpoint was published as `d93a30b`. The subsequent goal continuation is
local implementation and validation, without another push or deployment.
On 2026-09-13 the user requested another update to existing draft PR #40. This
checkpoint includes host-health alerts, DNS-log policy inspection/repair,
coordinated database restart, reviewed connection budgets and the Admin transfer
type-check fix. Publishing this checkpoint is authorized; subsequent goal work
remains local unless requested otherwise. The full plan is still incomplete.

Scope update, 2026-09-11: the user excluded GitHub integration. Do not add a
GitHub App connection, credentials, workflow polling, dashboard dispatch or
provider approval tracking. Release publication and deployment orchestration
remain in the existing GitHub workflow. Host-observed release history and bounded
executor recovery remain in scope, along with the other operations and transfers.

Scope update, 2026-09-11: the user deferred service-credential replacement and
rotation for now. Exclude Firebase account replacement, R2/GHCR/provider access
updates and database, JWT, internal-service, runner-reporting, backup-signing and
iOS compliance key rotations from current completion. Retain masked inventory,
existing account/password/passkey recovery, host identities and secret redaction.
The unfinished Firebase upload/validation code was removed before activation; no
provider credentials were configured or contacted.
Removal validation passed: 58 Windows Operations tests, with the Linux/Docker
acceptance tests skipped on that run, plus all 297 dashboard tests and the
production build. No credential-upload routes, capabilities or implementation
references remain. Existing access and configuration features remain validated.

Scope update, 2026-09-11: the user also excluded certificate and runner management
and then asked to resume the remaining work. Exclude dashboard TLS/APNs renewal,
upload, synchronization and activation, and CI runner registration, maintenance
and lifecycle controls. Remove these actions from both management admission and
host execution. Existing production certificate hooks, runner infrastructure and
masked configuration metadata remain. These excluded procedures are outside the
current operating drill and no-routine-server-login claim.

Scope update, 2026-09-11: the user excluded dashboard release rollback. Do not
implement rollback selection, compatibility admission or operator-requested
rollback execution. Release history and interrupted-deployment reconciliation
remain in scope. Existing release-pipeline failure safeguards and management
installer fallback remain part of their current infrastructure.

Scope update, 2026-09-13: DNS category dataset visibility and additional automated
setup/provisioning and management upgrades are excluded from this iteration.
Do not add dataset version/update-review UI or expand installation and upgrade
automation to satisfy completion. Preserve the existing dataset release pipeline,
versioned installer and fallback. Initial setup remains a documented prerequisite.
Protected management-state backups, documented manual recovery, validation of the
existing runtime controls, student-transfer acceptance and the complete operating
drill remain in scope. Earlier progress entries describing provisioning/upgrades as
remaining work are superseded by this scope update.

Further scope update, 2026-09-13: exclude the dashboard recovery-readiness checklist,
downloadable recovery manifest/runbook and automated restoration of the management
service. Keep protected management-state backups and a documented manual restore
procedure for catastrophic failure. Freeze editable runtime controls at the 19
already written: the six pool settings, session lifetime, passkey display name,
DNS upstream resolver, school timezone/country, Play Integrity requirement, four
DNS rate/burst limits, WebSocket connection limit and two error-reporting settings.
Finish their validation and real-service consumption checks; do not add further
optional settings. Existing read-only inventory and account recovery remain.
The user explicitly requested resuming implementation within this reduced scope.

## Progress as of 2026-09-13

The user requested publishing the current checkpoint to existing draft PR #40
and fixing CI errors. This authorizes committing and pushing the current branch
and running its verification workflow. It does not authorize merging or production
deployment. The full application drill remains incomplete at this checkpoint.

Student-transfer cross-service acceptance now passes 20 PostgreSQL cases plus
two Core ownership/WebSocket integration checks. Actual Admin transfers from a
developer or teacher are consumed by Android enrollment/check-in, iOS enrollment
and compliance policy, teacher authorization, queued notifications and durable
transfer reconciliation. Former-teacher purge preserves the transferred student
and enrolled devices; pending notifications recheck ownership and settled messages
are not replayed. The enrollment/transfer race exposed a token/student lock-order
conflict: Android and iOS token consumption now take the same student advisory
gate before locking a token and recheck expiry after waiting. The race cases pass
for both platforms and both source roles. Core tests, vet and lint pass; the
existing Admin CI job builds and runs the cross-service probe with PostgreSQL.
These tests use local provider recorders and an accepted iOS identity fixture;
physical devices, APNs and production credentials remain unverified.

Current local milestone after `2deaac4`: the frozen 19 runtime controls now include
passkey display name and HTTPS DNS resolver editing. General and pool writes run
private candidate Compose and actual-image preflights before touching the live
environment or saved recovery file. The preflight checks service ownership of
requested values, matching school timezones, required Play Integrity inputs and
a bounded real TLS/DNS response. It pins local image IDs, suppresses raw output,
starts no application workers/migrations, and rejects configuration drift during
validation. Saved-configuration recovery retains syntax-only compatibility with
older images. The normal Admin/Core/DNS Dockerfiles built successfully; native
Compose acceptance passed positive and rejected candidate cases with real images.
This proves preflight behavior, while all-setting runtime consumption remains part
of the full application drill.

Protected management-state backups are implemented with daily systemd units,
online SQLite snapshots, matching encryption-key validation, age-encrypted
archives, bounded private workspace cleanup and 14-archive retention. Independent
monitoring reports missing, failed or overdue backups without exposing secrets.
The manual catastrophic restore procedure quarantines sessions, challenges,
recovery codes, host identities, queued/running jobs and maintenance schedules.
Native age acceptance restored actual concurrently written SQLite state and verified
new login, preserved secrets and rejection of pre-loss authorization. Automated
restoration and dashboard recovery checklist/export remain excluded.

Validation: 420 Linux Operations tests pass with seven optional integration skips,
plus 16 bundle/shared-lock checks and five native Ubuntu systemd validation cases.
The relevant skipped Timescale policy cases were validated at the earlier policy
milestone; they were not rerun in this PostgreSQL-only image. The dashboard passes
343 tests, service-worker syntax, Vue typecheck and production build. Admin lint
and mypy pass; Core and DNS package/process tests and full vet pass. Compiled
browser acceptance uses actual Operations authentication, virtual passkey, recovery
codes, request admission and configuration parsing; deployment is simulated for
that browser test. Unicode/HTTPS edits, frozen confirmation payload, cancellation,
fresh inspection and management backup visibility pass in English desktop and
Turkish mobile layouts, with screenshots visually checked.

Remaining local acceptance covers the full real-application/independent-HTTPS operating drill,
including all 19 settings and actual verifier-job inputs. Production initial setup,
off-host management backup copies, offline key custody and physical device/passkey
behavior remain explicitly unverified. This milestone was published in `6ea5d57`
at the user's request, followed by CI fixes on the same branch. The full workflow
passed Admin, Core, DNS, dashboard, Android and isolated systemd checks after
preserving the subprocess Python library path and installing pinned age tools
without sudo. Timer fixtures now simulate root ownership under an ordinary test
user; 30 focused native timer/backup tests pass without root. The Admin image
installs Debian's patched `perl-base` and enforces version `5.40.1-6+deb13u1` or
newer; the actual image preflight passes. Full CI run `34753336917` passed all
17 jobs, including all six application/backup image builds and critical-vulnerability
scans. Its Operations suite passed 427 cases with one opt-in integration skip,
16 bundle checks, shared-lock checks and all native Docker rehearsals. Native
log acceptance now reuses the already loaded, pinned Timescale image.

With explicit user approval, the systemd-only base-workflow compatibility fix
was published on master as `cd1c5e0` and synchronized into this branch as `f3297f2`.
The synchronized commit has the identical Git tree tested in the successful full
run. Automatic PR run `34754169243` passed all 11 applicable checks; its six image
jobs are skipped by PR policy and covered by the full run. GitGuardian passed the
current head. Draft PR #40 was updated with these results. The feature PR was not
merged and nothing was deployed. Subsequent goal work remains local.

The preserved Ubuntu 24.04 guest has imported the real Admin/Core/DNS/NanoMDM/proxy,
backup and Timescale artifacts. The patched Admin artifact was refreshed separately;
its exact filesystem layers and patched Perl version were verified in the guest.
The independent manager serves the actual dashboard/API over verified local HTTPS
outside the guest. The real application has now initialized successfully and is
connected to that manager through the actual authenticated executor. All six
services report healthy, and a diagnostics request submitted from the compiled
HTTPS dashboard completed successfully. The earlier synthetic stack and its
disk/state remain intact. These local fixture releases are not published releases.

The initial deployment exposed a first-install guard that mistook Timescale's
extension-owned catalogs for application data. The local fix checks actual
extension membership and dumpable configuration, including advanced sequences,
while retaining rejection of user tables, background jobs and other databases.
Twelve real Timescale/PostgreSQL cases pass, alongside 32 deployment rehearsals,
16 bundle checks and 17 workflow contract tests. The corrected guard then passed
the actual Ubuntu first deployment, migrations, capacity gate and service health
checks. The existing Operations CI job now includes the native database rehearsal.

The first executor connection also exposed omitted nullable release metadata:
bootstrap bundles and initial attempts legitimately have no prior release. The
local reporting fix accepts this absent metadata without relaxing bundle identity,
successful outcome or backup evidence checks. Twenty-two focused reporting/API
tests pass, including first-install observation admission and unknown historical
schema metadata. The Linux Operations suite passes 424 tests with eight optional
integration skips; the native database guard was separately tested above. The live
manager now accepts the real executor's reports.

A real dashboard-requested backup also completed, including physical PostgreSQL
checks and encrypted upload to the local Minio fixture. With all six application
services stopped, fresh independent login, host observations and the outage
notification still worked. Recovery exposed a second deployment ordering issue:
the script queried the live schema before starting stopped PostgreSQL. The local
fix reads the revision after the existing database is healthy and before capacity,
backup or writer cutover. All 35 deployment scenarios and 16 bundle checks pass,
including stopped-database recovery and startup/schema-read failures. Native host
lock contention now returns a busy failure before any command; its completed
receipt cannot replay after the lock is released. The new immutable local fixture
release `v9.9.2` then passed the complete repeated outage: all six application
services stopped, fresh independent login and outage notification succeeded, and
dashboard reconciliation restored service through schema, capacity, fresh backup,
migration and health gates. Actual application HTTPS returned 200 and the independent
monitor sent recovery notification. A concurrent backup worker first caused a
safe busy rejection; a fresh reviewed request completed. The original unknown
receipt remains in history and is now marked reconciled, without replaying it.

Local HTTPS password login, virtual passkey registration and offline-code
activation passed. Browser automation uses a local certificate pin; independent
CA-chain and hostname checks also passed. Registry transport is restricted to
verified imported image identities; deployment and recovery gates run unchanged.
An offline code also restored the test account after loss of its virtual passkey;
replacement registration succeeded through the dashboard without modifying stored
authentication state directly. Six offline codes remain in the private fixture.
At this recovery checkpoint, all 19 settings, actual verifier-job consumption,
reboot and interrupted-release recovery still required real-service acceptance.
These new fixes and acceptance results remain local and unpushed.

The actual isolated verifier drill now passes. A fresh HTTPS dashboard request
ran the standard verification unit on a separate Ubuntu 24.04 verifier with its
own Docker daemon. It downloaded and decrypted the signed `v9.9.2` snapshot,
started the restored Timescale database, checked application/NanoMDM schemas,
critical tables and foreign-key state, and removed the disposable containers,
volume and network. The job completed in 49 seconds. The dashboard displays the
exact snapshot, both schema versions and successful receipt; its screenshot was
visually checked. All three actual container executions used the expected image
identities and configured inputs and exited successfully. A separate callback
recorder received the verification success notification.

The verifier's object identity can list/read only the backup prefix; attempted
writes and deletes were denied, with the permission canary preserved and then
cleaned up by the fixture administrator. Only the verifier received the decryption
identity and read-only credentials; it has the public signature key and no private
signing key. Secret mounts were read-only with the expected ownership/permissions.
Transport fixtures use local object storage, HTTPS trust and previously verified
image imports. This completes the actual verifier-job input and isolated-restore
acceptance. The fixture's missing versioned schedule templates were then installed,
and dashboard schedule repair restored the shipped service/timer definitions.
The weekly timer is enabled and active with a recorded next run. A second real
dashboard restore passed through that repaired service with no unit overrides;
its positive receipt and disposable-resource cleanup were verified. All-setting
runtime consumption, real-application reboot, interrupted-release recovery and
the final production setup/acceptance audit remain open.

Runtime acceptance found an ineffective session-duration range: Operations
accepted 5–10080 minutes, while the existing authentication policy clamps issued
sessions to at least seven days. New edits now accept 10080–43200 minutes
(7–30 days), preserving the existing seven-day minimum and legacy configuration
recovery. The dashboard explains the range and that it applies on session issuance
or refresh; the configuration example now uses the actual seven-day default.
The country control also explains its existing timezone-fallback semantics.
Authentication issuance/refresh checks pass for 7, 14 and 30 days, while the legacy
short-setting and forged-token protections remain covered. Nine focused Admin
tests, 425 Linux Operations tests (eight optional skips), all 343 dashboard tests
and the production build pass. English desktop and Turkish mobile forms were
rendered with actual independent authentication and visually checked.

The real application baseline confirms seven-day login expiry despite its legacy
90-minute fixture setting, the current passkey name and Istanbul schedule default.
A test student and schedule were created through authenticated APIs for preservation
checks. Local DNS, telemetry and integrity provider fixtures are prepared. The first
general-settings apply was rejected before mutation by a running backup worker;
after that worker finished, a fresh dashboard inspection and reviewed request were
submitted. The emulated guest became CPU-saturated and the apply failed. Its receipt
confirms restoration of the previous configuration file, while service recovery
failed and writers remained stopped. The failed receipt and recorded recovery target
are retained. This does not establish successful application of the 13 general
settings. Their consumption checks and the six pool controls remain pending.

Five additional isolated checks pass using the actual Admin/Core images with
network access disabled. Admin's normal configuration loader resolves TR without
an explicit timezone to Istanbul, rejects GB without one, and accepts GB with
London. Core's normal startup rejects missing Integrity credentials before
database initialization when verification is required; optional verification
allows database initialization. These checks establish the conditional controls,
while end-to-end runtime requests remain part of the active application drill.

The user supplied a native Ubuntu 24.04 CI runner and authorized temporary host
testing in a new home directory. Exact validated image archives and a checked
source-only package are staged there. Fresh test credentials and private keys
have been generated on that host, and the actual Compose configuration validates.
Only public CA/certificate files and a public encryption recipient cross the
fixture boundary; backup signing setup still awaits image loading. A separate
local HTTPS management interface has passed password,
passkey and recovery-code setup. Runner exclusivity checks found Android CI and
three release jobs depend on the heavy runner. The user approved a temporary
Android-to-medium routing change and confirmed Heavy as the test VM. That CI-only
change is published in `2340bc3`, with the same tree as the validated `fee00f9`.
The 15 base and 17 feature workflow checks pass. After confirming Heavy was idle
and two other online runners could accept Android, its runner service and cleanup
timer were paused with their restoration state retained. The private host relay
passes actual manager/provider TLS checks. Android CI passed on another medium
runner in run `34766691413`. The real application initialized successfully through
the existing bundle/deployment gates; all six services are healthy and its
boot-enabled executor is connected. Browser baseline checks pass actual HTTPS
login, seven-day session lifetime, passkey display name and default schedule
timezone. The native 13-setting dashboard apply is the next acceptance step.
Operations feature changes remain local and unpublished.

The first native settings request failed during preflight before modifying the
live environment. A read-only reproduction showed that the helper subprocess
could not import the Operations package from the application working directory.
The local fix supplies the loaded installation's library path and disables Python's
implicit working-directory import path. A real subprocess regression checks both
missing ambient `PYTHONPATH` and an application-directory package attempting to
shadow the validator. All 21 focused Linux checks and the full 426-test Linux
Operations suite pass, with eight optional integration skips. The fixed test
executor retains its preceding version and durable receipts. A separate fixture
firewall issue was then corrected with rules restricted to its private Docker
networks and relay ports. The third reviewed dashboard request successfully
applied all 13 general settings through the real deployment gates. Actual HTTPS
requests now confirm the 14-day session, new passkey display name, preserved
student, London schedule and Core school-day boundary, two-connection WebSocket
limit, changed DNS resolver, and both authenticated and pre-authentication DNS
rate/burst limits. The configured Integrity decoder reached the local provider
recorder and handled its rejection; no external provider was contacted. Correlated
Admin/Core/DNS transactions carry the selected telemetry environment and sample
rate. Admin's actual settings loader also consumes the selected country.

All six connection controls were subsequently reviewed and applied through the
HTTPS dashboard, with a combined application budget of 13. The running Core
process reports limits of four application and one MDM-reader connection; DNS
reports two. Twelve concurrent requests saturated Admin and NanoMDM at three
connections each while bounded fixture-only table locks held the requests. Admin
then returned to its configured two retained connections and completed all twelve
requests successfully. NanoMDM exercised only a nonexistent enrollment, without
contacting APNs. Test locks were rolled back and all six services remained healthy.
These checks complete runtime acceptance for the frozen 19 settings.

The actual-application reboot drill passed through the independent HTTPS
dashboard: verified fresh physical backup, orderly writer/database shutdown,
changed boot identity, automatic executor reconnection, ordered application
recovery and fresh independent HTTPS checks. All six services are healthy, the
PostgreSQL container is preserved, and student/device records plus seven
configuration/key-file hashes match the saved baseline. The independent manager
remained available throughout the drill.

Actual interrupted-release recovery also passed. A separate fixture deployment
process was killed after its real Admin migration/health gate, leaving Core/MDM
stopped, the preceding successful release unchanged and the new local target
recorded. A fresh independent dashboard login and passkey review recovered that
target. The original device credential works again; data and key hashes match,
the original interrupted outcome remains in history, and the successful recovery
links back to that attempt. No rollback or additional reboot was requested.
The final scope/setup audit is recorded in the acceptance document. The test host's
fixture integrations were removed, its original hosts/APT/firewall state was
restored, and Heavy plus its cleanup timer are active/enabled again. Android's
temporary routing was restored in `aebb311`, verified against the exact remote
commit. The 15 base and 17 feature workflow contracts pass. Data and receipts
remain retained. The user has authorized publishing the completed Operations
changes and acceptance evidence to existing draft PR #40.

The earlier published `2deaac4` checkpoint is described below.

This checkpoint adds the manager and executor/verifier input inventory after
the published `175d2a9` checkpoint. Configuration can inspect the manager without
registered hosts or production services, using its independent authenticated API.
Actual loaded manager origin, database/dashboard path presence and stored monitoring
state are distinct from the standard saved configuration. Host inspection reports
the executor's loaded identity and saved startup file; tokens and paths remain
withheld. Different public values and different private-path strings are identified.

Verifier inventory covers the standard environment file, lifecycle/image inputs
and standard decryption/public-signature-key files. It does not infer a one-shot
job's consumed values from the executor environment or from file presence. Custom
paths and unobserved job inputs remain unverified. The typed inventory describes
owners, secrecy, dependencies, workflows and restart/next-job effects. Bounded file
reads reject malformed JSON, duplicate definitions, symlinks and nonregular files;
uncatalogued values and names are withheld. Full verifier consumption and
management backup/recovery acceptance remain open.

The first full local run passes 402 Linux Operations tests with seven skips, plus
16 bundle and shared-lock checks, and 343 dashboard tests with service-worker
syntax, Vue typecheck and production build. The focused manager/API/executor run
passes 21 tests with one Windows-native skip; eight final metadata checks pass
after preserving public labels through result redaction. Native file protections
are covered by the Linux run. Compiled browser acceptance passes actual local
manager API and adapter inventory, no-host access, read-only requests without
step-up, saved/loaded differences, secret masking and host isolation. English/light
desktop and Turkish/dark mobile screenshots were visually inspected. This update
extends draft PR #40. Remaining runtime controls, management backup/recovery and
complete operating acceptance are still open; nothing is deployed.

Database connection-budget controls are implemented locally. **Configuration >
Database connection budget** reviews all six pool settings together, including
replica counts, live PostgreSQL limits and protected slots, operational reserve,
current usage and running container values. Candidate Compose configuration is
resolved privately before writing. Invalid existing values remain unverified and
can be replaced through a valid review; stale, changed or unsafe reviews cannot
authorize application. General configuration writes now require the dedicated
review for these six settings.

Application requires a fresh passkey, tested recovery codes, shared host lock and
an idle verified release. The review expires after one minute and is consumed only
after rechecking host revision, database process, container identities and current
capacity. Deployment uses the existing backup/capacity gates and recoverable
previous configuration. All expected running containers must expose the reviewed
values afterward; missing or mismatched evidence retains an unknown outcome.
The database ceiling is unchanged. Container settings do not establish actual
application consumption, which remains part of the full application drill.

Local checks pass 392 Linux Operations tests with seven skips, 16 bundle checks,
the shared-lock rehearsal and 21 final focused pool tests. The skipped Timescale
policy cases passed at the prior milestone. All 340 dashboard tests, service-worker
syntax, Vue typecheck and production build pass. The native Compose/PostgreSQL
rehearsal passes valid review consumption, invalid existing-value replacement,
stale container-setting rejection, matching replacement verification and rejection
after a database process/ceiling change. Its synthetic application containers,
database, network and volumes were removed. An earlier native review rejection
did not recur under metadata diagnostics; its cause is unconfirmed. An explicit
timeout regression verifies that a missing container inspection invalidates the
review and a fresh inspection is required. Ruff and 94 workflow/release/security
and Admin capacity contract checks pass. Compiled browser acceptance passes actual
local authentication, passkey and offline-code setup with synthetic host responses
for edit/re-review, frozen confirmation, exact review submission, invalid values,
stale/unsafe blocking and keyboard dismissal. English/light desktop and Turkish/dark
mobile screenshots were visually inspected. These milestones are included in the
requested 2026-09-13 checkpoint; they do not establish production readiness.

Coordinated database restart is implemented locally in the existing durable host
maintenance workflow. **Host maintenance > Review database restart** requires the same
fresh passkey, tested recovery codes, shared host lock, verified release, fresh
physical backup and independent public checks. It verifies every application
container stopped before stopping PostgreSQL, requires a clean database shutdown,
starts the retained database container and checks a new PostgreSQL process before
the normal ordered release recovery. The host is not rebooted. A persisted startup
boundary prevents an executor retry from repeating shutdown. Explicit recovery can
restore services after an interrupted attempt without claiming a database restart;
ordinary release reconciliation cannot clear its uncertain operation result.

Local acceptance passes 371 Linux Operations tests (seven optional/native-policy
skips, whose Timescale coverage passed at the preceding milestone), 16 release-bundle
checks and the shared-lock rehearsal. The focused maintenance/scheduling/API run
passes 98 tests with two Linux-only skips. All 336 dashboard tests, service-worker
syntax, Vue typecheck and production build pass. A new disposable Docker rehearsal
passes actual shutdown of five synthetic writers, clean PostgreSQL stop/start,
unchanged container and data, positive process/health evidence, idempotent startup
and resumed writes. Its project, private network and fixture volumes were removed.
Compiled browser acceptance also passes actual local login/passkey/recovery-code
setup and synthetic host responses for outage review, keyboard dismissal, exact
typed restart submission, independent-check waiting state and stale controls.
English/light desktop and Turkish/dark mobile layouts were visually inspected.
Ruff, whitespace and 83 workflow/release/security contract tests pass.
This is primitive-level native acceptance plus controller failure/replay tests;
the full real-application and independent HTTPS operating drill remains open.

DNS-log retention/compression inspection and reviewed policy repair are implemented
locally. Database now shows the current age threshold and cadence, enabled state,
eligible partition counts, compression state, last job result/start/success, next
start and failure totals. The fixed repair restores compression after seven days
on a 12-hour schedule or retention after 30 days on a 24-hour schedule. Retention
deletes whole eligible time partitions, so the review explicitly identifies its
permanent data effect. Configuration readiness and actual job success stay distinct.

Repair requires fresh authentication, the host's shared maintenance lock, an idle
deployment and a one-minute inspection bound to its host revision and database
identity/configuration. PostgreSQL rechecks that state under transaction locks
before changing metadata. Missing policies can be added; existing policy jobs keep
their IDs and failure history. Running jobs, custom ownership/validation, recovery,
unsupported layouts and changed reviews are blocked. The next run is scheduled
about one minute later; no synchronous chunk deletion/compression command is exposed.
An uncertain result requires a new complete policy inspection. Application-release
reconciliation cannot clear an uncertain policy repair.

Acceptance passes 364 Linux Operations tests against the pinned TimescaleDB 2.30.0
/ PostgreSQL 16 image, with one optional Docker inventory skip. This includes six
real TimescaleDB cases covering actual compression/deletion while retaining recent
data, missing/disabled/drifted policies, concurrent repairs, stale/replayed reviews,
and a deliberately timed-out scheduled job whose failure history survives repair.
A separate real Docker/psql executor rehearsal passes for both policies. The generic
PostgreSQL Linux run passes 358 tests, 16 release-bundle checks and shared locks;
the six Timescale-only cases are tested by the dedicated run. A final 23-test
API/store regression passes after isolating uncertain policy outcomes from release
reconciliation. All 335 dashboard tests, service-worker syntax, Vue typecheck and
production build pass. Real local Operations authentication/approval and compiled
browser checks pass in English/light desktop and Turkish/dark mobile, including
stale/unknown evidence, keyboard dismissal, correct typed submission and retained
job failure display. Screenshots were visually checked. Browser host execution is
synthetic; real database behavior is covered separately. Ruff, whitespace and all
83 selected workflow/release/security contract tests pass. The existing Operations
CI job is configured to exercise the pinned TimescaleDB image and CLI rehearsal;
these workflow changes have only been validated locally.

Full application consumption of
pool settings, remaining nonsecret settings, provisioning/management recovery,
transfer delivery acceptance and the complete application/independent HTTPS drill
remain in scope. No production host was contacted or changed.

Host-health Alerts v2 integration is now implemented locally. The independent
manager sends a bounded projection of active production/verifier host signals in
authenticated production-executor responses. The executor atomically publishes
only fixed signal names, host IDs/roles, source times and percentages; Core reads
that dedicated directory through a read-only mount. No new credential, arbitrary
command, hostname label, URL or raw diagnostic payload is introduced. The feed
remains optional until its first valid report.

Developer warnings now cover disk/inode/memory/swap/CPU pressure, positively failed
services, failed/drifted backup schedules, late worker connections/observations,
and an unavailable previously connected health feed. Source timestamps and durable
snapshot/signal watermarks prevent delayed or repeated reports from restamping
healthy evidence or reopening a recovered problem. Missing evidence cannot clear
an incident; recovery requires five minutes of fresh healthy observations. Retiring
a host explicitly ends monitoring without claiming healthy recovery. The independent
monitor also uses the same capacity thresholds. A failed report write does not
interrupt admitted host work. The executor's `UMask=0077` remains intact, with
explicit read access only for the sanitized report directory and file.

Local acceptance passes all 333 dashboard tests and production-build checks;
desktop English/light and mobile Turkish/dark browser checks of the compiled
drawer pass, including unavailable/recovered evidence and keyboard dismissal.
The full Linux Operations regression passes 351 tests with one opt-in skip,
16 bundle/backup checks and shared-lock checks. Eight subsequent native projection
checks also pass, including concurrent publication, unprivileged reading,
future-clock file replacement, rejection of malformed report identities/numbers,
and the authenticated manager/executor response path without blocking host work.
Core tests, vet, lint and the CI-selected PostgreSQL incident/VPN/removal suites pass.
Local lint temporarily normalized unchanged Windows line endings and restored
their original bytes; no unrelated formatting changes are included.
Database acceptance covers concurrent duplicate scans, teacher isolation, stale
source replay, recovery gaps, host retirement, malformed snapshots, and ingestion
of the real Linux-generated projection. That producer/consumer contract is included
in the existing Core CI job. Browser API fixtures and application writers remain
synthetic; the complete application/independent HTTPS operating drill is still open.

Published checkpoint CI: Core, DNS, dashboard, Android, Operations, backup checks,
Go lint and GitGuardian passed. Admin passed 379 tests and Ruff, then reported one
type inference error in the mixed policy-model transfer loop. Its local annotation
fix now passes mypy across all 60 Admin source files without changing transfer
behavior. `backup-lint` still runs the base branch's older systemd command because
CI intentionally uses `pull_request_target`; checking out the PR's source does not
replace the workflow instructions. The corrected isolated validator is already in
the PR and locally validated. A base-workflow update or explicitly selected branch
workflow is required to execute that new CI command; no runner modification or
workflow dispatch was performed. All 35 local release/workflow contracts pass.

Background-work Alerts v2 now detects overdue notification attempts and repair jobs
that the expiry worker has not processed. Both are developer warnings backed by
aggregate database evidence. Future retries, ordinary device-response waits and
notifications generated by these two detectors are excluded. Age alone never
asserts user impact. Query failures or invalid clock evidence cannot imply recovery;
five minutes of fresh healthy observations are required, and observation gaps reset
that recovery window. The drawer shows counts, age and observation time with EN/TR
guidance without exposing job payloads, recipients or device identities.
Core tests and vet pass, as do the CI-selected incident, VPN-recovery and removal
PostgreSQL suites. Background-work acceptance covers deadlines, concurrent
duplicate scans, changing counts, teacher isolation, failed reads and recovery gaps.
The appended partial-index migration passes concurrent upgrade and exact replay
against an existing migration ledger. All 331 dashboard tests, service-worker
syntax, Vue typechecking and production build pass. Browser acceptance of the
compiled drawer passes desktop English/light and mobile Turkish/dark, unavailable
and recovered evidence, keyboard dismissal and overflow checks using synthetic API
fixtures. The host-resource/service/timer feed is covered by the continuation above.

Remaining implementation includes database and nonsecret
settings procedures, provisioning and management upgrades/recovery, remaining
transfer enrollment/device-delivery acceptance, and the complete real-application
and independent HTTPS management drill. This checkpoint does not complete the plan.

Backup schedule repair now restores the versioned timer and service definitions,
including missing/damaged files and reviewed masks, after a configuration-bound
review and native candidate validation. It verifies loaded configuration and
activation, blocks active jobs and custom overrides, and preserves failed-job
evidence. Services & logs and Backups expose role-specific EN/TR controls; the
independent monitor distinguishes configuration drift from a failed backup job.
The Operations installer retains the fixed unit definitions in each immutable
version. The Linux regression passes 342 Operations tests with one opt-in skip,
16 bundle/backup checks and shared-lock checks. A subsequent API/monitor run
passes 26 tests, including elevated admission and exact timer-review replay.
All 329 dashboard tests, service-worker syntax, Vue typechecking and production
build pass. Authenticated local browser acceptance passes reviewed submission,
failure distinctions, override blocking, role scope, keyboard and EN/TR
desktop/mobile light/dark layouts. Native Ubuntu systemd acceptance passes
missing, damaged and masked definitions and preservation of failed-job evidence.
Its temporary verifier units were confirmed absent after cleanup. The browser's
host execution was synthetic; the native test used a harmless fixture job.

Log search is implemented in Services & logs with source/time/severity/request-ID
filters, fixed capture pagination, opt-in live refresh and redacted text export.
Each request covers at most 24 hours and the latest 500 captured lines; truncation,
failure and empty results are distinct. Redaction precedes filtering. Older
executors retain basic logs until they advertise the new capability. Local
validation passes 27 focused backend/API checks, all 326 dashboard tests,
service-worker syntax, Vue typechecking and the production build. Browser
acceptance covers the authenticated local API, filters, pagination, actual
downloads, HTML escaping, live refresh, verifier scope, keyboard controls and
EN/TR desktop/mobile light/dark layouts. A native Docker test passes timestamp,
time-range, exact request/severity and credential/multiline-key redaction checks.
Its repeatable repository rehearsal now runs in the existing Operations CI job.
Native Ubuntu journal capture also passes unit/time selection, timestamp parsing,
exact request/severity filtering and credential redaction using a transient test
unit. Production was not contacted.

The Ubuntu rehearsal found that its packaged Compose 2.40.3 lacks `start --wait`.
The maintenance guard correctly stopped before backup, writer shutdown or reboot.
Recovery now starts the retained PostgreSQL container by its verified ID and
checks its native health with a bounded wait before restoring writers. Missing or
unhealthy evidence, changed identity, paused/restarting containers and timeouts
retain recovery state. The local maintenance suite passes 37 tests with one
Linux-only skip; the full Linux regression passes 318 Operations tests with one
opt-in Docker projection skip, 16 bundle/backup checks and shared-lock checks.
The retained VM receipt recovered to ready after a fresh review, with all seven
fixture containers healthy and no reboot performed. Native replay and original
container identity checks passed. The next reboot request stopped at fresh-backup
validation before shutdown. Native inspection confirmed the VM's cached backup
image predates JSON receipt support, while its runtime helper matches the current
repository. The current image has now been rebuilt, imported and verified against
its exported manifest and script checksum; the old image is preserved. A fresh
recovery review completed for the same retained receipt, preserving the original
containers and native PostgreSQL health. The subsequent managed reboot passed
native acceptance: signed physical backup, drained writers remaining stopped
across boot, saved exclusion, ordered recovery of the same PostgreSQL container,
selection of the generated initramfs and exact replay without another reboot.
The next security-maintenance request installed two freshly reviewed packages,
rebooted and passed the same native recovery/replay checks. Final acceptance
compared installed package versions and dpkg status with the exact reviewed
candidates and verified recovery-input cleanup. The kernel remained
`6.8.0-139-generic`; this run does not establish a kernel-package upgrade.
These are native host tests with synthetic application writers; the
full application and independent HTTPS management drill remains outstanding.

Student-transfer acceptance now passes 12 real PostgreSQL checks. New cases cover
simultaneous duplicate requests and competing destinations, verifying exactly one
transfer receipt, audit event and device policy revision increment. Changes to
source/destination policies or Android/iOS device records after review reject the
old revision without changing ownership or expiring links; a fresh review succeeds.
The existing migration replay, source-purge/history, developer override and teacher
request serialization checks also pass. These are database acceptance results;
actual enrollment-handler races and device-delivery acceptance remain separate.

Checkpoint CI review: Admin passed 371 tests and failed one outdated assertion
that expected a separately uploaded Android version helper. Deployment now carries
that helper in the verified release bundle. The corrected test packs and verifies
the actual repository bundle and compares the helper bytes. All 35 release-policy
and workflow tests pass locally. The secret scanner flagged a synthetic URL in a
configuration test; its fixture now assembles userinfo while preserving rejection
coverage for all three public URL types. All 16 configuration-inventory tests pass.

Systemd lint now stages unchanged shipped units in an isolated validation root,
with fixed executable and OS dependency placeholders, without installing anything
on the CI host. This addresses the absent Operations virtual environment on CI.
Native Ubuntu validation passes all five checks, including rejection of missing
commands, required services, timer targets and service start commands. The check
runs for every systemd unit change and in release verification. Ruff passes.
These fixes pass local checks; current remote CI status is reported on PR #40.
The next published checkpoint also triggered GitGuardian on the log API's literal
redaction canary. That test now generates its canary per run while retaining the
same assertion that operation history contains no unredacted value.

### Earlier checkpoint evidence

The following entries retain earlier milestone evidence. Their test counts and
open-item statements describe those checkpoints; the current status above
supersedes them, including the now-passed native reboot/security-update checks.

Docker was restarted for this continuation. The old disposable VM wrapper was
gone. Its standalone checkpoint passed `qemu-img check`; a separate writable copy
booted without regenerating the database or signing keys. All temporary fixture
pauses were undone and all seven containers passed their native health checks.
The subsequent first maintenance request stopped safely at the Compose guard
described above. This cold start establishes fixture recovery only.

Scope clarification resolved, 2026-09-12: after confirming that planned reboot and
security-update recovery are implemented, the user asked to continue. Retain both
features. At the later requested checkpoint, work was paused. No HostMaintenance
request or guest reboot has been issued; the integrated flow remains unvalidated.
The failed fixture attempt was traced to software-emulation CPU pressure: Docker
timed out starting health probes for all seven containers. The corrected local
fixture lowers probe frequency and starts each synthetic writer sequentially.
Its real PostgreSQL/schema and health gates passed for all services, followed by
object-store bucket preparation. Database volumes and signing keys were preserved.
This completes fixture setup only; it does not establish an actual maintenance
reboot, integrated security-update recovery or the full application/manager drill.

Resources UI and hourly history now have an initial implementation. A dedicated
Resources tab displays current host readings, bounded container metadata, Docker
storage, 24-hour measurements and 30-day hourly peaks, with EN/TR labels and an
accessible measurement table. Missing readings split graph lines; stale or future
observations cannot appear as current values. History uses ratios from matching
capacity measurements and counts cached Docker scans once in their original hour.
The dashboard passed 321 tests, service-worker syntax, Vue typechecking and the
production build. Focused resource/history/monitoring checks passed 49 tests. The
full Linux regression passed 287 Operations tests (one opt-in Docker projection
skip), 16 bundle/backup checks and shared-lock checks. Browser acceptance passed
the real local authenticated API, detailed/hourly history, missing/stale/future
measurements, host switching, the accessible table and keyboard selection.
EN/TR desktop/mobile light/dark views were visually checked. The browser check
found and verified a correction to the resource selector's accessible label.
No production host was inspected or changed.

Resource collection now measures CPU intervals, I/O wait and stolen time from
native counters, reads rounded Docker storage totals, and projects only fixed
container limits, restart counts and OOM evidence. First samples, resets, stale
intervals, malformed observations and failed commands remain unavailable. Docker
storage scans are bounded and rate-limited with their original observation time.
Detailed history retains container identity so replacement cannot be confused
with a restart-count reset in the same container. Local validation passed 28
focused tests, a real Docker projection using an isolated stopped container, and
the full Linux regression: 284 Operations tests, one opt-in Docker projection
skip, 16 bundle/backup checks and shared-lock checks. Ruff and whitespace checks
passed. Resource alert integration remains unfinished; the subsequent UI/history
increment is described above. No commit, push or deployment was performed.

The real Ubuntu VM exposed a PostgreSQL health-probe failure: a timed-out shell
can orphan `pg_isready` to PostgreSQL's PID 1, which can mistake its nonzero exit
for a crashed server process and restart its backends. The VM process trace
confirmed an adopted probe. A controlled Docker rehearsal reproduced seven recovery
cycles with the shell control and zero with the production command using `exec`;
SQL remained usable in the corrected case despite the same probe timeouts.
Production, verifier, backup-test and CI PostgreSQL health commands now use `exec`
and TCP loopback, which also avoids accepting the temporary initialization server
as ready. The repository rehearsal is included in the existing Operations CI job.
Local validation passed that rehearsal, 256 Operations tests (one opt-in Docker
projection check skipped), 16 bundle/backup checks, shared-lock rehearsals, all 16
workflow contracts and all four affected Compose configurations. Ruff and the
whitespace check passed. These changes have not been committed, pushed or deployed.

Resource history now retains host measurement time and buckets samples by that
time. Missing, future or stale timestamps leave a gap; delayed retries and older
measurements in the same bucket cannot replace newer evidence. Heartbeat liveness
remains separate. The 32 focused monitoring/store/API checks passed. The full Linux
regression passed 256 Operations tests (one opt-in Docker projection check skipped),
all 16 bundle/backup checks and shared-lock rehearsals; Ruff and whitespace checks
passed. Resource collection and dashboard trends still require the remaining work
listed in this plan.

Monitoring correction: running containers with absent, empty, starting or unknown
health evidence now require attention instead of being reported healthy. Missing
state also stays unavailable; explicit stopped/unhealthy evidence remains a service
failure. Fresh positive observations are required to report recovery. All 36 focused
monitoring, verifier-reporting and maintenance-completion checks passed, as did
Ruff and the whitespace check. The full Linux regression passed 255 Operations
tests (one opt-in Docker projection check skipped), all 16 bundle/backup checks
and shared-lock rehearsals.

Ubuntu scheduling milestone: opt-in maintenance schedules now support selected weekdays,
an IANA time zone and a bounded start window. Explicit passkey review saves a
generation-checked schedule; lost responses retry the same request. Enabling or
editing chooses the next future window. Missed windows are skipped, account/recovery
approval is rechecked at admission and claim, and pausing cancels only queued work.
Each run refreshes package evidence before selecting exact updates or a required
reboot. The executor checks the window again after backup and before stopping
services. Interrupted shutdown intent with an uncertain outcome requires recovery
review; work already underway continues after the window closes.

The full Linux regression passed 247 Operations tests (one opt-in Docker projection
check skipped), all 16 bundle/backup checks and shared-lock rehearsals. The dashboard
passed 312 tests, service-worker syntax, Vue typechecking and the production build.
Native Ubuntu APT validation rejects periodic-install overrides before package
mutation; the managed stock timer leaves installed packages unchanged. The existing
authenticated update/recovery browser regression passes. Schedule browser acceptance
also passes real API approval, accepted-but-lost response retry, offline pause and
queued cancellation, run-history outcomes, EN/TR desktop/mobile light/dark and
keyboard dismissal. A replay correction preserves the skipped-window result after
a lost acknowledgement; focused maintenance/scheduling checks pass 57 tests, with
one Linux-only skip on Windows. A disposable VM booted the checksum-verified official
Ubuntu 24.04.4 image with its own kernel, systemd and boot identity. Actual systemd
coordination acceptance passed: the stock timer left installed packages unchanged,
deferred to a live operation lock and durable maintenance owner, and rejected a
periodic-install override before mutation. Its first test client timed out, but the
native service was independently confirmed successful before the complete acceptance
was rerun with a longer emulation allowance. Python dependency provisioning and
PostgreSQL, signed-backup and object-store image loading completed. The initial
database/object-store fixture hit the health-probe issue described above; its
database and signing keys are retained for corrected fixture activation.
The boot-persistent host-adapter test worker is installed and enabled; no maintenance
request or reboot has been issued. Its SQL application writers are synthetic, so
the VM host-adapter checks do not replace the complete application operating drill.
Native package inspection found two available security updates (`libc6` and
`libc-bin`); their indexes still need a verified refresh before review and apply.
The first native boot-file rehearsal stopped before mutation: the minimal cloud
image boots without an initramfs and does not install `initramfs-tools`. Standard
boot-generation tools were subsequently installed in the disposable VM, and native
generation produced its initramfs and GRUB entries. Native archive validation
passed for the 35,934,187-byte image. The disposable VM's boot configuration now
selects that generated image in its first GRUB entry; this selection was verified
from the guest. Booting through that entry still requires the actual reboot drill.
This generation check does not constitute a newer-kernel package upgrade.
Actual reboot, integrated security-update recovery and the complete operating
drill have not passed yet. These are
local results; production has not been inspected or changed.

Previous milestone: Ubuntu security maintenance now checks retained/download storage
before fetching and the actual package destinations before downtime, installation
and interrupted-journal replay. Budgets aggregate shared filesystems, resolve Ubuntu
directory links, reject read-only destinations and check free inodes. Boot/initramfs,
EFI, package-database, log and temporary staging capacity retain conservative
headroom. Package tar metadata is streamed without extraction; checksum mismatches,
unsupported paths/objects and excessive expansion block admission.

Recovery-input cleanup requires a durable closure after local service recovery;
an installed-package receipt alone cannot authorize deletion. It preserves all
unfinished/ambiguous inputs, at least seven days of completed inputs and the two
latest successful package installations. Retained state is bounded to 16 GiB and
64 snapshots. Descriptor-based cleanup rejects symlinks, special files and nested
mounts, preserves authorization until deletion is durable, and resumes after a lost
cleanup acknowledgement. Cleanup failure stays separate from local service success;
the dashboard offers recovery retry while blocking a new interruption.

Validation: the full Linux regression passed 211 Operations tests (one opt-in Docker
projection check skipped), all 16 bundle/backup checks and shared-lock rehearsals.
The dashboard passed 308 tests, service-worker syntax, Vue typechecking and the
production build. A disposable Ubuntu 24.04 container passed actual security-package
installation, native unpack interruption, capacity rejection before dirty-journal
mutation, offline recovery with global indexes removed, exact completion replay,
four adversarial journal cases and idempotent closure of retained inputs using
fixture local-ready evidence. These checks do not establish real host reboot,
initramfs generation or production service recovery. Authenticated browser
acceptance passes the cleanup warning, blocked new interruptions, recovery retry
review, retained exact maintenance identity and independent-public-check states.
EN/TR desktop/mobile light/dark screens and keyboard dismissal were checked.

Ubuntu's native automatic-update services now enter the shared
host operation lock and defer while a durable maintenance owner exists, including
after reboot. Versioned executor installation adds only its fixed systemd drop-ins
and disables native periodic installation, automatic reboot and shutdown-time
installation. Package installation now belongs to reviewed or scheduled Vidi
maintenance. It preserves normal timer schedules and package selection, never stops an active updater, and
restores prior file contents, ownership and modes if configuration fails. Native
APT overrides, unguarded/multiple service commands, pending daemon reload and active
update services block maintenance admission. New host maintenance also checks for
an already pending shutdown before backup or service interruption.

The dashboard exposes ready, running and unavailable coordination. Native Ubuntu
24.04 checks passed APT policy/override handling and systemd unit validation without
starting package installation. The Linux regression passed 164 Operations tests
(one opt-in Docker projection check skipped), all 16 bundle/backup checks and
shared-lock rehearsals. The final focused Linux coordination suite passed 18 tests,
including replacement followed by a directory-sync failure and preservation of
prior file permissions. All 307 dashboard tests/build and authenticated browser
acceptance pass, including disabled maintenance for busy/unavailable coordination.
Actual systemd manager acceptance subsequently passed as recorded above; reboot
remains part of the unfinished VM drill.

Reviewed Ubuntu security installation is connected to the
maintenance workflow. A fresh package observation binds the exact candidate set;
the helper retains signed indexes and checksum-verified downloads before backup
and service shutdown. Installation persists intent before native package changes,
verifies exact installed versions and enters the existing reboot/recovery gates.
Interrupted package recovery validates the dpkg journal against the reviewed set
before native replay, then completes only the retained package plan. Unrelated
version changes, partial packages and newly held targets block recovery.

A disposable Ubuntu 24.04 container passed actual installation of the reviewed
`libc6`/`libc-bin` update, interruption after native unpack, dirty-journal recovery
with global indexes removed and network proxies unavailable, and completion replay
without another installation. Four adversarial native journal cases were rejected
before package mutation or maintenance intent. These are package/container checks,
not a real host reboot. The focused suite passes 70 tests with one Linux-only check
skipped on Windows. The full Linux run passes 142 Operations tests, with the opt-in
Docker projection check skipped, all 16 bundle/backup tests and shared-lock checks.
All 307 dashboard tests and the production build pass; Ruff passes.
Authenticated browser acceptance also passes exact update fingerprints, separate
installation/recovery impact reviews, interrupted progress, stale inventory and
unverified public recovery states. The review shows package names and before/after
versions; desktop/mobile EN/TR light/dark screenshots were visually checked, with
keyboard dismissal and viewport bounds covered. No production API calls occurred.

Ubuntu work still open: actual Ubuntu reboot/recovery acceptance including
boot-file generation, and the complete dashboard operating drill. No
production host was contacted, updated or restarted.

Certificate operations and runner registration/maintenance have
been removed from admission, execution and dashboard controls. Rejection checks
cover stale clients and executor commands. Previously queued certificate/runner
actions are cancelled before execution; running and unknown receipts retain their
outcomes. Existing production hooks remain.

Database diagnostics now expose bounded connection use, blockers, transaction age,
and public-table storage statistics without query text or row contents. A fresh
inspection can authorize cancellation of one active blocker or separately reviewed
session termination. The executor rechecks server/backend/query/transaction/state
identities and current blocking under the shared host lock, and blocks remediation
during deployment/recovery. Signal delivery is distinct from observed recovery.
Lost responses remain unknown; a new inspection permits a new reviewed decision
without erasing the original uncertainty or clearing unrelated unknown operations.
Real PostgreSQL acceptance covers cancellation, termination, changed query/backend
identity, protected clients and private-data exclusion. CI now runs this acceptance
in the existing Operations job against an isolated PostgreSQL service.
Validation: 71 Linux Operations tests passed, including real PostgreSQL and the
bundled-executor rehearsal. The optional Docker projection test passed separately.
All 15 Linux bundle/backup-receipt tests, shared-lock rehearsals and 16 workflow
contracts passed; workflow YAML parses and Ruff passes. Docker Desktop is running
again. All 301 dashboard tests and production
build pass. Browser acceptance and visual inspection cover distinct impact reviews,
exact queued targets, stale/failed snapshots, removed runner registration and
EN/TR desktop/mobile light/dark with no production API calls. Resource trends and
database policy repair were completed in later milestones above; coordinated
database restart remains unfinished.

Host reboot/recovery now has a dashboard flow for Ubuntu 24.04. It checks the saved
runtime bundle and boot services, verifies a fresh physical backup, stops writers
before PostgreSQL, persists reboot intent and preserves maintenance admission
across restart. Recovery starts the same PostgreSQL container before the normal
release gates. Repeated requests do not send a second reboot. Unclean PostgreSQL
shutdown blocks reboot. Explicit recovery uses the retained receipt and never
requests another reboot. A new host observation plus fresh independent checks of
the exact configured public endpoints are required before reporting success.
Missing public evidence times out as unverified, retaining local recovery evidence.
The final Linux run passed 96 Operations tests, including the unclean-shutdown
cases, all 16 bundle/backup-receipt tests and the shared-lock rehearsal. The
dashboard build passes all 304 tests.
Real local sign-in, passkey and recovery-code gates, separate reboot/recovery
reviews, exact queued identities, stale observations and unverified public checks
passed browser acceptance and EN/TR desktop/mobile light/dark visual inspection.
These tests simulate the boot transition. An actual Ubuntu/systemd reboot and
package-update rehearsal remain required. Security installation and scheduling
were subsequently added as recorded above. No production host was contacted or restarted.
Ubuntu security-package availability and index refresh now have dashboard controls
under Host maintenance. The native helper preserves holds/exclusions, selects
trusted security candidates and release dependencies, and binds candidate
checksums, package state, effective policy and index contents. Index refresh takes
the shared maintenance lock and rejects partial repository failures. A protected
receipt binds a successful refresh to the source/configuration and index contents
for six hours; changed, failed or older evidence stays unverified. Explicit source
options that disable trust, transport or date checks are unsupported. This initial
inspection/index-refresh milestone did not install packages.
The disposable Ubuntu 24.04 rehearsal passed a real signed-index refresh, repeated
stable inspections, source-change invalidation and partial repository failure
without changing installed packages or returning private repository errors. The
focused package/API/store/public-maintenance checks passed 41 tests. The final
Linux regression passed 116 Operations tests (one opt-in Docker check skipped),
all 16 bundle/backup-receipt tests and the shared-lock rehearsal. All 306
dashboard tests and the production build passed. Authenticated browser acceptance
and EN/TR desktop/mobile light/dark visual checks passed; failed or stale package
observations do not resurrect an older green inventory. Installation and native
package recovery were subsequently added as recorded in the latest milestone above;
scheduling was subsequently implemented; an actual Ubuntu reboot remains open.

At this earlier checkpoint, next work included resource Alerts v2 integration,
remaining database/settings procedures, provisioning and management recovery,
transfer acceptance and the complete application/independent-manager operating
drill. The latest progress and publication authorization above supersede this entry.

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
- Host release history and executor recovery controls, remaining non-secret settings,
  host updates/reboot and the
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

Resumed validation: the four Ruff findings are resolved. All 15 Linux bundle/backup
receipt tests and all 32 deployment scenarios pass, including successful recovery
and a failed recovery that retains its target without guessing a schema downgrade.
Operations passes 36 tests; the dashboard build passes 297 tests. These checks
precede the next credential-management milestone and must be refreshed as it changes.

Request recovery now persists the exact reviewed body in browser storage before
submission. Actor-scoped receipt lookup survives lost responses; transactional
withdrawal retains a cancellation record that blocks delayed submissions. Running
or unknown operations retain their real outcomes. Browser checks passed closed-tab
lost-response recovery without resubmission and cancellation before a delayed
request arrives. Release history was checked visually in English/Turkish,
desktop/mobile and light/dark, with no production API requests.

The Linux Operations suite now also exercises the real bundle helper and both host
locks while restoring configuration after an interrupted bundled apply. All 43
Linux Operations tests pass. The complete remote operating drill remains unfinished.
Password management and offline recovery codes are implemented. A set must be saved
and tested before host changes; the service retains only code hashes. A code grants
a ten-minute credential-repair session, revokes old sessions and cannot authorize
host changes. Replacement passkey enrollment retires that recovery session. Tests
cover single use, concurrent replay, replacement activation, expired drafts, session
revocation and code exclusion from exports. Windows Operations tests pass 42 cases;
the bundled configuration test passes separately in Linux.
Browser acceptance passed code generation/activation, code sign-in, password reset
and replacement passkey enrollment. See [the access guide](operations-recovery.md).
The production inventory now catalogs 119 inputs, with owner, type, dependencies,
secrecy and change workflow. Seventeen non-secret runtime settings can be staged
through the deployment gates. CI checks catalog coverage against the environment
example, Compose interpolation, Admin settings and literal Core/DNS environment
readers. The eight mounted asset groups expose Docker mount metadata only.
Running container environments, file values and catalog defaults are separate;
container values do not prove application-loaded state or provider validity.
Unknown entries, malformed values, duplicates, interpolation, unavailable Docker
and stopped containers remain explicit. The writer handles exported settings and
does not rewrite setting-like text inside multiline material.
Validation: 59 Linux Operations tests passed; the optional Docker projection test
passed separately against two isolated containers with synthetic secret canaries.
No canary values or arbitrary host paths appeared in the inspection output. The
dashboard production build passed all 297 tests. Browser acceptance and visual
inspection passed configuration search, pagination, drift/default distinctions,
masked metadata, stale observations and EN/TR desktop/mobile light/dark views.
Management/verifier-specific inputs, application-loaded effective state,
and remaining non-secret settings still need completion. Service-credential change
flows are deferred by the scope update above, rather than an unfinished acceptance
requirement for this iteration. The rest of the Operations plan is still incomplete.
Continue the remaining settings,
maintenance, recovery, diagnostics and transfer acceptance work packages.
Explicit release rollback is excluded by the user's scope update. Artifact verification and pinned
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
and the independent management path, plus the explicitly excluded provider,
credential, certificate and runner procedures. An individual application crash,
failed release, or exhausted application database pool must not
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
| Configuration | Runtime `.env`, mounted files, and GitHub Variables/Secrets; Android minimum version already editable | Typed settings, effective-versus-pending values, dependency validation and atomic apply; service-credential changes deferred |
| Certificates and integrations | TLS sync/renewal scripts; APNs installation and topic activation are documented manual steps | Certificate management and service-credential changes excluded; retain existing automation and masked inventory |
| Backups | Dev status and manual backup queue, scheduled production worker, separate verifier scripts | Snapshot history, verifier heartbeat and last successful restore test, request verification, repair scheduling, recovery readiness |
| Database | Bounded pools, deploy capacity gate and new `database_degraded` monitor | Capacity chart and per-service usage, slow/blocked transaction metadata, storage/retention health and guided bounded remediation |
| Maintenance | Application maintenance mode and Apple DNS diagnostics | Coordinated maintenance windows, timer health/repair, host security updates, planned reboot and return-to-service checks |
| CI runners | Disk-pressure watchdog, safe cleanup, active-job interlock and incident ingestion | Dashboard runner management excluded; retain existing runner infrastructure |
| Notifications | Alerts v2 and developer push; many system catalog entries lack producers | Wire supported signals with evidence; independent outage detection and delivery when production DB/Core/FCM cannot report |

The metrics endpoint now reports unavailable DNS counters after failed or invalid
upstream responses, and the dashboard displays that state explicitly. The Alerts
guide identifies the implemented database, background-work and host-health
producers separately from catalog entries that still lack evidence.

## Dashboard organization

Keep the existing application screens. Group infrastructure work under a compact
developer-only **Operations** area:

- **Overview:** what needs attention, affected services, latest observations,
  current release, capacity, backup readiness and recent operations.
- **Services & logs:** service details, host resources, dependencies, bounded
  logs, diagnostics, and supported restart/recovery actions.
- **Releases:** host-observed release/bundle identity, local deployment receipts,
  recovery readiness and compatible executor recovery. GitHub workflow status and
  publication controls are excluded.
- **Configuration:** application settings, masked integration metadata,
  pending changes, validation results and apply history.
- **Backups:** extend the existing page with snapshot and isolated verification
  history, scheduling, and recovery readiness.
- **Infrastructure:** database diagnostics, production host maintenance,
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

Install a versioned systemd executor on production and
the verifier. Prefer outbound authenticated connections to the management service.
Each host gets a separate revocable identity and an explicit capability list.
The executor accepts typed operations bound to a host, expiry, expected release/
configuration revision and unique operation ID; it validates them locally again.

Reuse existing deployment and backup scripts, including their certificate safety
gates. Dedicated certificate and runner adapters are excluded. Add narrow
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
  matrix. Preserve existing deployment locks and certificate hooks. Avoid nested
  lock deadlocks.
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
and integration-failure evidence into Alerts v2 with recovery
conditions and deduplication. An external probe reports complete application,
database and management-path outages through a separately configured delivery
channel. FCM acceptance and queued MDM commands remain distinct from device success.

### 2. Service and host maintenance

Offer diagnostics, an allowlisted service restart, current-release reconciliation,
and timer repair. Classify restart actions: a proxy
reload differs from a Core restart; Admin startup can run migrations, and MDM/Core
writer operations must follow the existing ordering and compatibility gates.
No generic "restart everything" implementation may bypass `deploy.sh`.

Add automatic security-maintenance scheduling, update availability, reboot-required
status and an explicit planned reboot flow. Verify a fresh backup, record impact,
drain work where applicable, execute the supported host procedure, and verify
return to service through the independent executor and public probes. Database
image/major-version upgrades require a separate rehearsed migration workflow;
they are not ordinary application or unattended package updates.
The user confirmed Ubuntu 24.04 for production on 2026-09-11. Implement and
rehearse that host-update adapter; report other OS versions as unsupported rather
than guessing a package-management procedure.
Reboot implementation must persist intent and the prior boot identity before
interruption, retain the shared maintenance exclusion through restart, and resume
ordered recovery from durable state. A reboot request being accepted is not a
successful return-to-service result. Preserve the existing `unless-stopped`
container policy so manually drained writers cannot race initialization at boot.

Runner management is excluded by the user's scope update. Existing job interlocks,
watchdogs and cleanup automation remain part of the current runner infrastructure.

### 3. Release history and recovery

Do not integrate the dashboard or management service with GitHub. Source review,
build/publication, deployment requests, workflow retries and environment approvals
remain in the existing GitHub workflow. No GitHub App setup or credentials are
required by the operations dashboard.

Show release tag, commit, image identity, verification state, bundle and local
deployment receipts from host observations. Expose bounded recovery through the
executor using reconciliation of locally available verified bundles. Dashboard
release rollback is excluded. Missing evidence stays unavailable; host observations do not
claim that a provider workflow or Android publication succeeded.

Keep protected GitHub environments, artifact/signature checks, backup requirement,
database capacity gate, compliance preflight, ordered cutover and public smoke
checks in the release pipeline.
CI deployment and executor-initiated maintenance must share host serialization.

Preserve `.deploy/recovery-required` evidence and reconcile its recorded target;
a corrected release can still be deployed through the existing workflow. Distinguish
server deployment, Play publication, Android latest finalization and minimum
version policy. Dashboard rollback selection and execution are not part of this iteration.

### 4. Settings and masked inventory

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

Deferred by the user's scope update: Firebase credential replacement, R2/GHCR
authentication updates, runner-reporting and paired internal-key changes,
backup-signing key changes, iOS compliance key rotation and JWT/database-key
rotation. These are not current implementation or acceptance requirements.
Existing credentials and retained key material must still be preserved; never
regenerate the CA or discard retained keys through a generic reset button.

Certificate management is excluded: no TLS renewal/synchronization, APNs uploads
or topic activation controls. Existing validated renewal/deployment hooks and
masked mount metadata remain. Domain/RP-origin changes require a separately
reviewed migration that preserves passkeys and enrolled clients; do not make
certificate-dependent origin migrations editable through generic settings.

DNS category dataset visibility is excluded from this iteration. The existing
pinned-manifest and verified image/release workflow remains in place.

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
the current backup contract. Recovery-readiness checklist UI and downloadable
recovery manifest/runbook are excluded. Keep recovery procedures in documentation
and run the existing isolated verification flow from the independent interface.
Actual destructive restore or replacement-host cutover remains the catastrophic
recovery path and requires explicit snapshot, target, data-loss interval and
cutover approval. Management-service restoration uses the documented manual
procedure and protected backups; automated management restoration is excluded.

## Delivery sequence and acceptance gates

| Phase | Deliverable | Completion evidence |
| --- | --- | --- |
| A | Student transfer in existing developer student/teacher screens; independent application workstream | Dev-to-teacher and teacher-to-teacher moves preserve devices/history, update policy ownership, revoke old-teacher access and withstand source-teacher purge |
| 1 | Typed capability inventory, operation contracts, management service and executor bootstrap, independent authentication | Fresh-browser recovery sign-in and host diagnostics work with production Admin/Core/PostgreSQL/proxy stopped; unsupported commands, replay and unauthorized roles are rejected |
| 2 | Overview, resources, database diagnostics, logs, operation history, independent outage notifications | Missing probes never show healthy; secrets are absent from exports; a production DB outage is detected outside the stack |
| 3 | Guarded service/timer actions, shared serialization, backup adapter | Concurrent requests do not duplicate execution; executor/network failures reconcile; a recoverable service outage is fixed without a terminal |
| 4 | Host release/bundle history and interrupted deployment reconciliation; dashboard rollback excluded | Rehearsed failed deploy and recovery preserve data, required schema/keys and Android metadata; host progress survives loss of the main panel without GitHub integration |
| 5 | Typed configuration and developer account lifecycle; service-key and certificate changes excluded | Invalid changes fail before apply; previous usable state is recoverable; no secret readback; dashboard account changes survive restart |
| 6 | Backup/verifier reporting and requests, scheduled host maintenance | Restore drill passes in isolation; planned reboot returns healthy; worker failures have dashboard recovery |
| 7 | Migration of in-scope runbooks and end-to-end operations acceptance | Every in-scope recurring procedure maps to automation or a tested dashboard flow; exceptions include catastrophic recovery and the explicitly excluded provider, credential, certificate, runner, release rollback, dataset visibility and automated setup/upgrade procedures |

Phases 1 and 2 establish the shared foundation. Mutations in phases 3 through 6
depend on it; phase 7 is required before claiming the no-routine-SSH outcome.
Each phase can ship separately, but a read-only health page alone is not completion.
Workstream A can ship first and is included in final dashboard acceptance.

Use an isolated worktree for implementation if concurrent work appears. Extend
existing Admin, Core, shell/deployment and dashboard tests where the contracts
live. Run the dashboard production build and browser-check mobile/desktop,
light/dark and keyboard flows. Exercise concurrency, request replay, revoked
credentials, stale observations, executor crash, unavailable DB, failed configuration
apply, deploy interruption and secret redaction in integration tests. Run Linux
systemd/Docker rehearsals on disposable hosts; Windows unit tests cannot establish
that those operational flows work. Keep code checks, staging rehearsals and real
production verification reported separately.

## Initial setup and completion boundary

Initial setup must configure the management host, trusted host identities,
executor services, recovery credentials, verifier reporting and independent
notification route using the documented installation procedure. Additional
automated setup/provisioning and management-upgrade workflows are outside this
iteration. Preserve the existing versioned installer, readiness checks and fallback.
Protected management-state backups and a documented, locally rehearsed manual
restore remain required. Automated management restoration is excluded.

Before implementation, choose the management host/origin, infrastructure provider
and independent notification destination. Those details are not available from
the repository; they do not block implementing the capability model and local
rehearsals, but they do block production activation and the final no-SSH claim.

Acceptance is a recorded operating drill: detect a service failure, inspect its
logs, recover it, deploy and recover a failed release, apply a non-secret setting,
request and verify a backup, and reboot
the host from the dashboard. Repeat critical recovery with the main panel down.
No interactive server command may be needed for any of those scenarios.
GitHub integration, service-credential replacement/rotation, certificate management,
runner management, dashboard release rollback, DNS category dataset visibility,
automated setup/upgrades, recovery checklist/export UI, automated management
restoration and additional optional runtime settings are outside this iteration's operating drill and
no-routine-SSH claim until the user brings them back into scope.

## Repository evidence

- [Dashboard routes](../dashboard/src/router.ts), [metrics endpoint](../services/admin/app/routers/dev.py), [metrics view](../dashboard/src/views/MetricsView.vue).
- [Developer authorization](../services/admin/app/core/permissions.py), [account startup](../services/admin/app/main.py), [maintenance UI](../dashboard/src/views/MaintenanceView.vue).
- [Student administration](../services/admin/app/routers/teacher_students.py), [token ownership](../services/admin/app/routers/teacher_tokens.py), [teacher purge](../services/admin/app/core/teacher_lifecycle.py), [student groups](../services/admin/app/models/student_group.py).
- [Backup API](../services/admin/app/routers/dev_backups.py), [backup and recovery](backup-recovery.md).
- [Production deployment](production-deployment.md), [release workflow](../.github/workflows/release.yml), [deployment script](../deploy/production/deploy.sh).
- [Database capacity](database-capacity.md), [database monitor](../services/core/internal/api/database_capacity.go), [Alerts v2](alerts-v2.md).
- [Proxy certificates](proxy-certificates.md), [runner maintenance](runner-maintenance.md), [runtime configuration template](.env.example).
- [Operations contracts](contracts-operations.md), [category update workflow](../.github/workflows/category-data-update.yml).
