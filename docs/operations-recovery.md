# Independent Operations access

The Operations service runs on its own host and HTTPS origin. Its account,
passkeys and offline recovery codes are independent of the application account
and production PostgreSQL. Provision the management service and each host executor
once using [operations.env.example](operations.env.example) and
[operations-executor.json.example](operations-executor.json.example).

Production activation needs:

1. A separate management host and HTTPS origin that stay reachable when the
   application host, its database or its proxy fails.
2. Distinct registered host identities, a boot-enabled executor and Ubuntu 24.04
   update coordination, deployed through the normal release workflow.
3. A recovery account, enrolled passkeys and a tested offline recovery-code set,
   stored separately from the management host.
4. Independent public health probes and a tested notification destination.
5. An isolated backup verifier with read-only object access and its own
   decryption identity, and verified schedules.
6. Encrypted management-state backups with an off-host copy and offline key
   custody.

## Background-work alerts

The main developer dashboard's **System Alerts** reports two Core processing
delays. **Notification queue delayed** means unfinished notification work is at
least five minutes past its next scheduled attempt; a future retry does not count.
**Repair expiry worker delayed** means a repair job has remained unprocessed for
five minutes since its latest state update, beyond the ordinary device-response
timeout. The detectors exclude their own notification jobs to avoid a warning
keeping itself alive.

The drawer shows the overdue count, longest wait and observation time. Use
**Operations > Services & logs** to inspect Core logs and, if required, review
reconciliation of the current release. These alerts expose aggregate evidence only.
They do not establish device repair, notification delivery or current user impact.
Both remain warnings regardless of age. Recovery requires five minutes of fresh
healthy queue observations; a failed database read, invalid clock or missing
observation cannot establish recovery.

These detectors run in Core and require its PostgreSQL connection. The independent
Operations monitor remains necessary when Core or the database is unavailable.
No new credential or deployment setting is required for the queue detectors. Core
startup applies the appended partial index for pending repair jobs; its upgrade and
repeat execution were tested against an existing migration ledger.

## Host-health alerts

After upgrading the manager and production executor, deploy the corresponding
application release so Core has its new read-only health-report mount. Existing
host identities carry the report; no additional API key is required. The executor
creates `<runtime-root>/.operations-health/current.json` and Core reads it as
`/app/operations-health/current.json`. The directory is mode 0755 and the report
0644, while the executor's private state and identity retain their current private
permissions. Only validated signal names, host IDs/roles, timestamps and percentages
enter this file. The projection is capped at 64 active hosts and 256 KiB. Keep this
runtime directory out of source bundles and Docker build contexts.

The main developer dashboard's **System Alerts** now shows resource, service,
backup-schedule and worker warnings. Open an alert for its host identity, signal,
observation time and a link to **Operations**. Disk, inode and available-memory
headroom warn at 10% or less; CPU warns at 90% busy, and swap at 80% used. Disk
headroom includes reserved space unavailable to ordinary processes. These are
warnings about current capacity, not proof of student impact. Review resource
history before choosing a remediation. Failed service state or health probes and
failed/drifted backup schedules have separate evidence and guidance.

A worker heartbeat older than 90 seconds and a resource observation older than
120 seconds are distinct signals. Long-running operations can keep the worker
connected while its earlier measurements become stale. A heartbeat never refreshes
those measurements. Missing, invalid, incomplete or future-dated reports cannot
establish healthy recovery. Reports older than 120 seconds are unavailable; the
feed warns only after a valid report previously connected it. Five minutes of new
healthy observations are required for recovery, and unavailable evidence resets
that window. A retired host ends monitoring explicitly, without claiming the host
or its services became healthy. Replayed snapshots and rewritten older measurements
are ignored using durable database watermarks.

This feed is supplementary to independent outage notifications. It requires Core,
PostgreSQL and a connected production executor, so it cannot deliver an alert
through a completely failed application stack. Keep the independent HTTPS probes
and separate notification destination configured and tested. Upgrade the manager
before executors; older versions safely omit/ignore the extra response field.
Report publication failure never aborts a host operation. Local acceptance includes
the authenticated response path, Linux file permissions for Core's unprivileged
user, real PostgreSQL ingestion and EN/TR browser checks. It does not replace the
full application and independent HTTPS management drill.

## Initial provisioning

On the separate management host, configure `/etc/vidi/operations.env`, build the
dashboard, and run `deploy/install-operations.sh manager VERSION` from the reviewed
source checkout as root. Use a unique immutable installation version. Configure
an independent HTTPS proxy for the selected origin, forwarding to the loopback
listener at `127.0.0.1:8010`; it must not depend on the production proxy or its TLS.
The proxy must overwrite `X-Forwarded-For` with the connecting client's address and
`X-Forwarded-Proto` with `https`. The service trusts these headers only from
`127.0.0.1`, so login limits distinguish remote clients without trusting forwarded
headers received directly from other peers. Keep the application listener bound
to loopback and do not configure a wildcard trusted-proxy range.

Bootstrap the first account as the service user, so its protected SQLite state
retains the correct owner. The password prompt keeps credentials out of argv:

```bash
cd /opt/vidi-operations/current/services/operations
sudo -u vidi-operations /opt/vidi-operations/venv/bin/python -m vidi_ops.provision
```

After setting up passkeys and offline codes below, register each managed host
under **Access**. Put its separately issued identity into the executor JSON
configuration at `/etc/vidi/operations-executor.json`, owned by root with mode 0600.
Set the role, runtime root and executor state directory for that host; run
`deploy/install-operations.sh executor VERSION` there. The executor connects
outbound to the configured management origin. Production and verifier
hosts have different capabilities; registration alone does not establish readiness.

On Ubuntu 24.04 production executors, the installer also coordinates the stock APT
services with Vidi's shared maintenance lock. It adds its own service drop-ins and
a fixed APT policy for periodic installation, reboot and shutdown after the new executor passes
readiness. It does not stop running package tools or change timer schedules. A
failed coordination configuration restores the prior contents, ownership and modes
of its files; unrelated systemd overrides remain untouched.

The initial installation still needs independent TLS and monitoring configuration.
Additional automated setup and management-upgrade workflows are outside this
iteration; the existing installer and fallback remain available. DNS category
dataset visibility is also excluded. Protected management-state backups and
documented manual disaster recovery remain in scope. Automated management restore
and dashboard recovery checklist/export are excluded.
Do not claim the no-routine-server-login outcome until the plan's complete operating
and management-recovery drills have passed.

## Set up recovery access

1. Sign in to the independent recovery origin with the account created during
   provisioning. Add a passkey for this exact origin.
2. Under **Access**, generate offline recovery codes. Download or securely record
   the eight codes somewhere separate from the management host and your passkeys.
   The service retains hashes and cannot show these codes again.
3. Enter one saved code to test and activate the set. Testing consumes that code;
   seven remain. Host-changing operations are unavailable until this succeeds.
4. Enroll another passkey when practical. Register trusted hosts and verify their
   observed identities and capabilities before requesting an operation.

Generating a replacement set does not immediately invalidate the old set. The old
codes stop working only when the replacement set is successfully tested and
activated. An unconfirmed draft expires after 15 minutes. Repeating an activation
after a lost response reports the same active set without consuming another code.

## Recover a lost passkey or password

Choose **Use an offline recovery code** on the sign-in screen and enter the account
name and one unused code. Each code works once; sign-in revokes previous sessions.
This creates a ten-minute credential-recovery session that cannot authorize host
changes or generate more codes.

Reset the password under **Access** if needed, then add a replacement passkey.
Successful passkey enrollment closes the recovery session and establishes a fresh
verified session. Revoke lost passkeys and generate/test replacement offline codes
as needed. A password change also revokes existing Operations sessions.

If both the passkeys and all offline codes are lost, access recovery belongs to
the catastrophic management-host recovery procedure below. Automated management
restoration is outside this iteration.

## Protect management state

The management database contains Operations accounts, passkeys, recovery-code
hashes, host identities, the operation journal, monitoring state and schedules.
Its matching `.key` decrypts the notification endpoint and other private management
values. Back up the database, key and `/etc/vidi/operations.env` together. Production
PostgreSQL backups do not include this state.

During initial setup, install `age` on the management host using Ubuntu's package
manager. On a separate trusted workstation, generate a recovery identity and its
public recipient:

```bash
age-keygen -o vidi-operations-recovery.agekey
age-keygen -y vidi-operations-recovery.agekey > operations-backup.recipient
```

Keep the private `.agekey` offline, separate from both the management host and the
backup storage. Transfer only `operations-backup.recipient` to the manager. Install
it at `/etc/vidi/operations-backup.recipient`, owned by root, mode 0644. The current
backup accepts one native age recipient. Keep the matching recovery identity for
as long as any encrypted archive needs it.

From the reviewed source checkout on the management host:

```bash
sudo install -m 0644 deploy/systemd/vidi-operations-backup.service /etc/systemd/system/
sudo install -m 0644 deploy/systemd/vidi-operations-backup.timer /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl start vidi-operations-backup.service
sudo systemctl enable --now vidi-operations-backup.timer
```

The fixed job reads `OPS_DATABASE` from the existing management environment. Its
default is `/var/lib/vidi-operations/operations.sqlite`. A custom state location
requires a matching reviewed `ReadWritePaths` override in the unit. The backup job
runs with no network access. It takes an online SQLite snapshot, including committed
WAL transactions, verifies integrity and the database/key pair, then streams three
fixed archive members through age encryption. It does not stop the manager.

Completed archives are published atomically under
`/var/lib/vidi-operations-backups`, with directory mode 0700 and file mode 0600.
The most recent completed archive and 13 earlier archives are retained. Daily
backups run at 03:30 UTC with up to 15 minutes of jitter and catch up after downtime.
The job requires 1.25 GiB of free space and limits the database snapshot to 512 MiB.
Failed encryption retains previous archives. Interrupted private snapshot files
are removed on the next run only when they match the job's known workspace shape.

**Independent monitoring** shows the last successful archive creation. A failed
attempt, missing/invalid receipt or absence of success for 36 hours needs attention
and uses the existing debounced outage notifications. This receipt does not prove
an off-host copy or a successful restore. A completely failed management host still
needs external monitoring.

Configure your existing backup provider to copy completed `operations-*.tar.gz.age`
files to independent storage, with its own retention and failure notifications.
Exclude `.backup.lock` and `.snapshot-*`. Keep the public recipient, reviewed
installation version, HTTPS origin/RP ID, executor locations and these instructions
with the disaster-recovery records. Local archives alone cannot recover host loss.
Rehearse a restore from the off-host copy and offline identity before relying on it.

## Manually restore a lost management host

Use this procedure only for catastrophic management-state loss. The archive restores
account and authorization state as of its snapshot time; it cannot establish what
happened on production afterward. If compromise is suspected, first review which
accounts, passkeys, host identities and notification endpoints must be replaced.
Restore only an archive from your trusted backup store. Possession of an age public
recipient lets anyone encrypt a file; encryption alone does not identify its author.

1. Fence the old manager so it cannot return and issue work. Stop the replacement
   `vidi-operations.service` and its backup timer. Stop
   `vidi-operations-executor.service` on every managed host while reconciling; this
   does not prove a previously started deployment or maintenance job has stopped.
   Preserve each host's runtime recovery files and inspect any open operation.
2. Install the recorded, reviewed management version on a clean replacement host.
   Preserve the original independent HTTPS origin and RP ID so retained passkeys
   can authenticate. Keep the listener inaccessible externally until the following
   checks and credential review finish. Do not bootstrap a new account into the
   restored database or combine it with existing SQLite WAL/SHM files.
3. In an owner-only temporary directory on a trusted recovery machine, decrypt the
   selected archive using the offline identity:

   ```bash
   umask 077
   age --decrypt --identity /secure/vidi-operations-recovery.agekey \
     --output management.tar.gz /trusted-backups/SELECTED.tar.gz.age
   tar -tvzf management.tar.gz
   ```

   Require exactly `operations.sqlite`, `operations.key` and `operations.env`, all
   regular files with mode 0600, without links, extra entries or path components.
   Extract only those files into the private directory after checking the listing.
   Check `PRAGMA quick_check` returns only `ok` and `PRAGMA foreign_key_check` returns
   no rows using `sqlite3 operations.sqlite`. Preserve an untouched encrypted archive
   before editing the extracted copy.
4. With the manager still stopped, quarantine saved access and work in the extracted
   SQLite copy. Run these statements as one transaction:

   ```sql
   BEGIN IMMEDIATE;
   DELETE FROM sessions;
   DELETE FROM recovery_sessions;
   DELETE FROM challenges;
   UPDATE recovery_codes SET active=0;
   UPDATE hosts SET active=0;
   UPDATE operations SET status='unknown' WHERE status IN ('queued','running');
   DELETE FROM maintenance_schedules;
   UPDATE maintenance_runs SET phase='attention',reason='manual_management_restore'
     WHERE phase NOT IN ('succeeded','skipped','attention');
   COMMIT;
   ```

   Retain the operation and audit history. Unknown operations require inspection
   of the actual host before reconciliation; do not requeue them from the backup.
   Review retained accounts and passkeys for revocations made after the snapshot.
   If both account authentication methods were lost, an authorized administrator
   must reset the account locally before reconnecting; the backup is not an
   authentication bypass.
5. Install the database and matching key into the configured, clean state directory,
   owned by `vidi-operations`, mode 0600. Install `operations.env` as root with group
   `vidi-operations`, mode 0640, and verify its recorded origin, state and installation
   paths. Never generate a replacement `.key` for restored ciphertext. Do not copy
   a backup success receipt from the old host.
6. Start only the management service. Verify sign-in, a retained passkey and secret
   decryption, then replace and test offline recovery codes. Old sessions, challenges,
   codes and host tokens must fail. Keep external notifications disabled until the
   restored destination has been reviewed. Register fresh host identities and
   replace the corresponding executor files; retain the old inactive host records
   as journal history. Reconnect one executor at a time, inspect its actual state
   and reconcile open work before enabling any new operation. Review and recreate
   maintenance schedules explicitly.
7. Verify independent HTTPS access and notifications, reinstall the public age
   recipient and backup units, create a new backup, and check the off-host copy.
   Remove the decrypted archive, extracted files and private identity from the
   recovery machine according to its storage protection procedure.

Local acceptance uses native age encryption, a concurrent SQLite writer and manual
restoration into a separate directory. It verifies preserved secrets, fresh login,
rejected old sessions/recovery codes/host identities, quarantined jobs and removed
schedules. That test does not establish the production off-host copy, its offline
key custody, retained physical passkeys or the replacement host's HTTPS setup.

## Resolve a request with a missing response

The browser saves each reviewed operation's body, revision and request ID before
sending it. If the response is lost, **Requests awaiting confirmation** remains
available after reopening the page. Sign in to the same Operations account.

- **Check result** retrieves the original operation without executing it again.
- **Retry saved request** sends its exact original body and ID. The server returns
  an existing receipt rather than admitting a second operation.
- **Withdraw before execution** records cancellation even if the original request
  is still in transit. A later arrival cannot reopen admission. If execution has
  already started, withdrawal reports its actual state and does not interrupt it.

An unknown outcome stays unknown until the host is reconciled. Cancelling a
browser dialog, closing a tab, or losing a connection does not stop host work.

## Inspect host release recovery

**Releases & recovery** shows saved bundle identities, the latest attempt and the
last successful deployment separately. A held deployment lock reports work in
progress; an unfinished receipt with no writer lock reports an interrupted attempt.
Missing or inconsistent records do not establish a healthy deployment.

Reconciliation validates the recorded local bundle and runs its ordered deployment
checks. An interrupted migration does not supply an inferred downgrade target.
Failed recovery retains the target and recovery evidence for another guarded
attempt. Dashboard release rollback is excluded by the user's scope update.
Artifact provenance and release publication stay in the existing workflow; the Operations
dashboard does not integrate with GitHub.

## Repair backup schedules

Under **Services & logs** or **Backups**, inspect **Backup schedules** and refresh
diagnostics before choosing **Repair schedule**. Production exposes the scheduled
backup, manual-request worker and freshness watchdog. A verifier exposes only its
weekly restore-verification schedule. A passkey verification (once per sign-in) and tested
offline recovery codes are required for repair.

The review binds the shipped and installed timer/service definitions, ownership,
permissions, masks and loaded configuration. A changed review is rejected before
writing. Repair restores the versioned definitions, including a missing or damaged
unit or a reviewed mask, validates the candidate with native systemd, reloads the
definitions, enables the timer and verifies its loaded identity and active state.
The existing intervals and retention contract are preserved. A missed persistent
timer may start its job immediately; the review explains that effect.

Repair does not stop a running backup or verifier, clear a failed job's evidence,
or treat an enabled schedule as a successful backup. Inspect the separate backup
or verifier receipt and service logs for job results. The independent monitor
keeps configuration drift and failed jobs in attention after a timer is enabled.
Custom drop-ins, foreign unit links and definitions managed outside this
installation are reported as unsupported; repair does not overwrite them.

If writing or reloading is interrupted, refresh diagnostics and resolve the
original operation receipt before requesting a fresh repair. The next reviewed
repair converges to the shipped definitions; it does not restore an arbitrary
previous command. Missing backup runtime files must be provisioned first.

Each immutable Operations installation now carries the eight backup unit files.
Upgrade the manager and dashboard before the executors so the manager accepts the
new timer observations. Older observations do not enable the new repair controls.
Native systemd acceptance can be rehearsed on a disposable host with
`VIDI_TEST_NATIVE_TIMERS=1` and `scripts/tests/operations-timer-rehearsal.py` using
`PYTHONPATH=services/operations`. The test requires absent verifier units, runs a
harmless fixture job and removes only its own temporary configuration.

## Search and export service logs

Open **Services & logs** and select a source, local start/end times, severity and
an optional complete request ID. Each search covers at most 24 hours and captures
up to the latest 500 lines in that range. Filters apply to that bounded capture;
an empty result does not prove that older logs contain no matching event. A limit
notice means the range should be narrowed to inspect more records. Results have
50 lines per page, newest first, and remain tied to the reviewed source and range.

**Start live tail** refreshes the last 30 minutes every 30 seconds while the tab
is visible and the host is available. It skips overlapping work and stops after
ten minutes, on a failed/unknown capture or when the host goes offline. **Export
redacted logs** downloads the current capture, including its time range and limit
status. Credentials and key material are redacted before filtering or persistence;
there is no raw-log download or arbitrary file/command input. Unrecognized severity
or request-ID formats remain unknown instead of being inferred from message text.

Production sources are the seven application/database services (including the
Relay dataplane) and the three backup timer service journals. The verifier
exposes only its verification journal. Log
search requires an authenticated Operations session and an executor advertising
`search_logs`. An older executor retains its existing basic log-view action until
it is upgraded. Search remains available during interrupted maintenance.

## Diagnose database blocking

Open **Database** and run **Inspect database**. The snapshot shows connection use,
reserved-slot headroom, blocking and long-running sessions, and bounded public-table
storage statistics. It excludes query text, row contents, database names and unknown
application names. Table row counts are estimates; Timescale chunks are included in
database size but not their parent relation's size.

From a fresh snapshot, **Review query cancellation** targets one active application
query currently blocking another session. **Session termination** is a separate
review: it disconnects the selected session and rolls back its uncommitted work.
Unknown clients, backup/migration tools and recovery sessions have no controls.
Both actions require saved/tested recovery codes, recent passkey verification, the
shared host lock and an idle, consistent versioned deployment. The executor rechecks
the server, backend, query, transaction and state timestamps and whether that backend
still blocks other sessions. An inspection expires after one minute; changed targets
are rejected and require another inspection.

A successful signal receipt means PostgreSQL accepted the signal. Inspect again to
confirm the blocker cleared. A lost signal response remains **Outcome unknown** and
is never automatically retried. A later successful inspection records the new
evidence and permits a fresh operator decision, retaining the original uncertainty.
It does not clear unknown deployment or other host operations. These semantics follow
[PostgreSQL's server signalling functions](https://www.postgresql.org/docs/16/functions-admin.html#FUNCTIONS-ADMIN-SIGNAL).

CI exercises actual locking, cancellation, termination and identity changes against
an isolated PostgreSQL service. For a local isolated test cluster, set
`VIDI_TEST_OPERATIONS_POSTGRES_URL` and run `services/operations/tests/test_database_postgres.py`
with `asyncpg` installed. This test creates and removes a uniquely named fixture
database; the supplied role needs database-creation privileges. Never point it at
production. Policy inspection/repair is described below. Coordinated PostgreSQL
restart is available under **Host maintenance**, using the procedure below.

## Inspect and repair DNS-log policies

Open the production host's **Database** section and choose **Inspect policies**.
The view reports the fixed `public.dns_logs` hypertable's compression, age thresholds,
cadence, eligible time partitions and scheduled-job evidence. It reads only metadata;
raw job configuration, error messages, SQL text and DNS/student rows are not exported.
A failed or unsupported inspection leaves the state unavailable. TimescaleDB 2.x
metadata must match the supported views and table layout; local acceptance and CI
use TimescaleDB 2.30.0 on PostgreSQL 16. This flow does not install or upgrade extensions.

**Review policy repair** restores one selected policy:

- **Compression:** chunks older than seven days, checked every 12 hours, grouped
  by `device_id` and ordered by `queried_at DESC`.
- **Retention:** whole chunks whose time range is older than 30 days, checked
  every 24 hours. This can permanently delete old DNS history; the review shows
  the current/proposed threshold and eligible partition count. Chunk retention
  is not an exact per-row deletion deadline and has no undo through this action.

Repair requires saved/tested offline recovery codes, a recent verified passkey,
a fresh one-minute inspection, an unchanged host revision, the shared host lock
and an idle, consistent deployment. PostgreSQL rechecks the server/database/table,
compression layout and job configuration under transaction locks before applying.
Schema or configuration changes after review reject that review. Running jobs,
custom owners or validation functions, unsupported layouts and recovery mode are
blocked. DNS log readers/writers may briefly wait for the metadata transaction;
the server enforces a one-second lock deadline and five-second statement deadline.

The procedure uses the extension's policy APIs and `alter_job`, keeping an existing
job's identity and failure history. It schedules the next attempt for about one
minute later. The background scheduler can then compress/delete eligible partitions;
the repair itself does not issue a synchronous chunk-processing command. **Policy
configured** describes metadata, while **Last job result**, successful completion
time and failure counters describe execution. A previous failed job remains shown
until a new result is observed. Inspect again to verify its outcome and space usage.

If an acknowledgement or verification is lost, the operation remains **Outcome
unknown**. Run **Inspect policies** again before making a new explicit decision.
Only a fresh, complete policy report permits that decision; application-release
reconciliation does not establish what happened to the policy. A failed inspection
invalidates the executor's previous review. A repeated old review cannot be reused.

For local acceptance, `VIDI_TEST_OPERATIONS_TIMESCALE_URL` points the tests in
`services/operations/tests/test_database_policies_postgres.py` at a disposable
TimescaleDB instance. They create/drop unique fixture databases, exercise actual
compression and retention, and deliberately fail a scheduled job. The repeatable
`python scripts/tests/operations-policy-rehearsal.py` additionally checks the real
Docker/psql command adapter in its own container with networking disabled and
automatic cleanup. Set `VIDI_TEST_DOCKER_CONTEXT` when the local Docker context
is not the default. Both run in the existing Operations CI job.

The job/configuration distinction follows the extension's
[job statistics](https://github.com/timescale/docs/blob/latest/api/informational-views/job_stats.md)
and [job alteration API](https://github.com/timescale/docs/blob/latest/api/jobs-automation/alter_job.md).

## Review database connection limits

Under the production host's **Configuration** section, choose **Inspect connection
budget**. Review the configured budget, proposed budget, live PostgreSQL ceiling
and protected slots, current usage and values observed in running containers.
The six limits cover Admin retained/overflow connections, Core application/MDM
connections, DNS and NanoMDM. Replica counts contribute to the totals.

Edit the limits and choose **Review proposed limits** before **Apply reviewed
budget**. The confirmation retains all six reviewed values and describes the
temporary application outage. The proposed budget must leave 20 usable connections
for operations, and more than ten usable slots must currently be unused. Current
invalid values stay unverified; a valid replacement can
still be reviewed. Custom application commands, multiple workers and separate
runtime environment files require their own reviewed configuration procedure.

Applying requires a fresh passkey, tested offline recovery codes, the shared host
lock, an idle verified release and a review no older than one minute. The executor
rechecks the host configuration, database process, container identities and live
capacity. Expired reviews, inspection failures or changed evidence require another
inspection. Only the reviewed identity is submitted; values are read from the
private saved review. General runtime-setting writes cannot bypass this procedure.

The change uses the current release's backup, capacity and deployment gates. A
failed deployment restores the previous environment and attempts normal release
recovery. After deployment, every expected running container must expose the
reviewed limits and the live capacity check must still pass. Missing or different
settings leave the outcome unknown and require inspection and configuration
recovery. The procedure never changes PostgreSQL's connection ceiling.

Container environment values establish configuration only; they do not measure
active connections or prove that an application consumed those values. Missing
image defaults remain unverified. The disposable
`python scripts/tests/operations-pool-budget-rehearsal.py` exercises actual Compose,
PostgreSQL capacity, invalid-value replacement, stale running settings and changed
server rejection with synthetic application containers. It cleans up its own
project, containers and volumes. The separate full-application acceptance drill
also applied all six limits through the dashboard, checked actual Core/DNS startup
limits, and saturated the running Admin/NanoMDM pools with twelve concurrent
fixture requests. Both stopped at their reviewed ceilings, and Admin returned to
its configured retained connection count afterward.

## Restart PostgreSQL with coordinated service recovery

Under **Host maintenance**, select **Review database restart** and review the temporary
service outage. The action requires the supported Ubuntu installation, an idle
verified release, fresh passkey verification, tested offline recovery codes and
independent public health checks configured under **Monitoring**.

The executor retains the release and container identities, verifies a fresh
physical backup, stops application services and verifies their stopped state.
It then stops PostgreSQL cleanly and starts the same container. A healthy container
and a new PostgreSQL process must be observed before the existing deployment gates
restore application services. The Ubuntu host stays running. Local recovery and
independent public checks appear separately; both must pass for success.

After an interruption or unknown response, inspect the saved maintenance result
and use **Review maintenance recovery**. Startup can resume from its saved boundary
without repeating database shutdown. If the original attempt failed before the
database stopped, recovery can restore service while explicitly reporting that a
database restart was not confirmed. A normal release reconciliation does not
resolve the uncertain maintenance record.

Local acceptance covers controller failure/replay paths and an isolated real
PostgreSQL container with five synthetic writers. The complete application and
independent HTTPS operating drill is still required before production acceptance.

## Plan a host reboot or recover an interruption

Choose the production host and open **Host maintenance**. This workflow supports
Ubuntu 24.04. The installed Operations executor and saved production bundle must
include the maintenance admission helper and `verify-runtime` command, and the
installed backup runtime must support the `maintenance` receipt mode. Native Ubuntu
update coordination must be ready, as described below. Docker and
the executor must be persistently enabled at boot. These prerequisites arrive with
the versioned installation and production release; older hosts do not advertise
the action. No production host has been installed, updated or rebooted during development.

Configure independent application health endpoints under **Monitoring**, save/test
offline recovery codes under **Access**, and verify a passkey. **Review planned
reboot** identifies the host, release and service interruption. The executor:

1. Verifies the saved runtime files and records the existing container identities.
2. Creates a fresh physical backup and validates its release, schema, timestamp,
   signature, physical checks and remote ciphertext checks.
3. Stops application writers, then PostgreSQL. A forced or OOM PostgreSQL exit
   blocks reboot and retains a recovery record.
4. Saves reboot intent and the prior boot ID before requesting reboot exactly once.
5. After a new boot, checks the stopped container identities, starts the same
   PostgreSQL container and runs the saved release's ordered reconciliation gates.

The shared operations lock is supplemented by `.deploy/maintenance-owner`, which
survives reboot and blocks unrelated deploy/backup/configuration work. Only the
matching maintenance receipt with an inherited, verified lock may continue.
Docker's existing [`unless-stopped` policy](https://docs.docker.com/engine/containers/start-containers-automatically/)
keeps manually stopped writers from starting before recovery. This workflow does
not recreate or upgrade PostgreSQL. Recovery starts the saved container by its
verified ID and waits up to 180 seconds for its native Docker health check. Missing
health data, a changed identity, a paused/restarting container, failed startup or
an unhealthy result preserves the recovery record and blocks ordered writer startup. This
also supports Ubuntu's packaged Compose when `start --wait` is unavailable. It then
runs the normal deployment checks; it does not bypass initialization or migration gates.

**Local services recovered** does not mean the operation has succeeded. The
management service requires a subsequent healthy host observation and successful,
fresh public probes matching the endpoint configuration saved when the operation
was requested. Pre-reboot green checks and changed endpoints cannot satisfy it.
After ten minutes without matching evidence, the result remains explicitly
unverified and retains its local recovery receipt.

If the host returns without completing recovery, use **Review maintenance
recovery** with the saved identity. This checks for pending shutdown work and
restores services without requesting another reboot. It can also request a fresh
independent verification after local recovery. Lost executor acknowledgements
retain the original operation identity; stale observations disable new actions.
Corrupt receipts or changed database container identities remain blocked rather
than guessing a recovery target. Monitor alerts expose a missing receipt or a
maintenance operation that needs a new recovery review.

Local acceptance covers durable receipts, simulated boot changes, real Linux locks,
bundle integrity, failure/replay handling, independent completion evidence and the
authenticated browser flow. A native Ubuntu 24.04 VM also passed the managed
reboot, signed physical backup, stopped-container persistence, generated initramfs
selection, recovery of the same PostgreSQL container and exact replay without a
second reboot. Its application writers were synthetic. A subsequent Ubuntu 24.04
drill used the actual six-service application and independent HTTPS manager:
fresh signed backup, confirmed reboot, automatic executor reconnection, ordered
recovery and independent HTTPS checks all passed. Stable student/device data and
seven configuration/key-file hashes matched afterward. Automatic
scheduling uses the same workflow, as described below; see
[Ubuntu's automatic-update procedure](https://ubuntu.com/server/docs/how-to/software/automatic-updates/).

## Inspect Ubuntu security updates

On the production host's **Host maintenance** page, use **Inspect packages** to
read available Ubuntu 24.04 security candidates. **Refresh package indexes**
retrieves the signed indexes and then inspects the candidates. Both operations
show installed and candidate versions, distinguish security packages from release
dependencies, and preserve package holds and exclusions. They do not install
packages, upgrade PostgreSQL images, change Ubuntu's automatic-update schedule or
restart services. Manual installation and automatic scheduling have separate
reviews below.

The managed host needs its Ubuntu-supplied `python3-apt` and `unattended-upgrades`
packages. The helper uses `/usr/bin/python3`, independently of the Operations
virtual environment. Other distributions, alternate APT state/source locations,
insecure repository options, broken package state or unavailable native tools
produce an unavailable result. The Operations installer does not silently install
these host dependencies. It preserves package selection and timer schedules while
routing package installation and required reboots through Vidi maintenance.

Index refresh holds the shared host-maintenance lock and fails if any repository
cannot be refreshed. It records successful refresh evidence in the executor's
protected `security-index.json`, bound to private source/configuration digests and
the actual index contents. Evidence expires after six hours and is invalidated
before another refresh attempt. A changed source configuration or index invalidates
it. Without this evidence, the dashboard labels index freshness unverified, even
when the cached package list is empty. Package observations older than two minutes
are also labelled stale. A failed latest inspection replaces the earlier inventory
view; its original result remains in operation history.

Local acceptance includes a real signed-index refresh in a disposable Ubuntu
24.04 container, a failed repository, source changes, stable repeated inspections,
unchanged installed package state, strict public metadata and the authenticated
EN/TR browser flow. Those inspection tests do not establish a host reboot.

## Review and recover Ubuntu security installation

After a fresh successful inspection, **Review updates and reboot** binds the
review to that exact package fingerprint. The inventory must be no older than two
minutes, with a verified index refresh within six hours. Fresh passkey verification,
tested offline recovery codes and configured independent public probes are also
required. The management service and executor both recheck admission; a changed
package plan requires another inspection and review.

Before downtime, the executor retains the signed indexes and checksum-verified
package downloads in protected recovery state. It rejects insufficient space and
configuration-file conflicts that need intervention. It then verifies a fresh
physical backup, stops application writers and PostgreSQL, and installs the reviewed
security packages and required release dependencies. Package holds remain in force;
the helper rejects removals, downgrades and unrelated package changes. A native
package success alone does not finish maintenance: the confirmed reboot, ordered
service recovery and fresh independent health checks must also pass.

If installation is interrupted, **Review maintenance recovery** uses the same
maintenance identity. It drains services before recovering the retained package
plan, then starts PostgreSQL and runs the normal release gates. The package helper
validates an interrupted dpkg journal before allowing dpkg to replay it. Newly held
targets, unexpected versions and unrelated partial packages block recovery without
guessing a replacement plan. Recovery uses the retained indexes and downloads even
when the global index cache is absent. The frontend lock remains held during native
journal replay, following the [dpkg locking contract](https://wiki.debian.org/Teams/Dpkg/FAQ).

Explicit recovery does not request another reboot. If a new boot has not been
observed, the dashboard says so. Local service recovery with unavailable public
checks remains unverified. Repeated acknowledgements inspect actual package state
and do not reinstall an already completed update.

Local Ubuntu 24.04 container acceptance covers real installation, interruption
after native unpack, dirty-journal recovery without network access, exact completion
replay, and rejection of unreviewed journal changes before mutation. The full Linux
Operations regression and authenticated browser acceptance also pass. The update
review lists exact before/after package versions; EN/TR desktop/mobile light/dark,
keyboard dismissal, progress and unverified-recovery states were checked. A native
Ubuntu 24.04 VM then installed two reviewed packages, rebooted, restored its saved
containers, cleared retained update inputs and passed exact replay. Acceptance
verified dpkg installed versions/status against the reviewed candidates. Its
kernel remained unchanged, and its application writers were synthetic. The full
application and independent HTTPS operating drill remains required before
production activation. Recovery-input
retention and filesystem-specific capacity checks are described below.

## Ubuntu update storage safeguards

Before downloading, maintenance reserves space for both the native APT downloads
and protected recovery copies, including signed indexes. Before backup/downtime,
the helper checks the actual package archive destinations without extracting files.
It repeats capacity checks before installing packages or replaying an interrupted
dpkg journal. Shared filesystems combine their budgets; separate filesystems must
each have sufficient free bytes and inodes. Read-only destinations are rejected.
The checks include `/boot`, EFI when present, package state, logs and temporary
initramfs staging. They reserve conservative headroom rather than treating the
net installed-size difference as peak space. They cannot prevent unrelated disk
growth or bound every package-maintainer script. Actual boot-file generation still
belongs to the Ubuntu VM acceptance drill.

Package recovery state has a fixed 16 GiB/64-snapshot bound. Cleanup preserves all
unfinished or ambiguous maintenance, at least seven days of completed recovery
inputs, and the two latest successful package installations. It removes only the
executor's exact closed package snapshots; it never removes installed kernels,
application data, Docker volumes or production backups. Symlinks, special files,
changed receipts and nested mounts block cleanup. A durable closure after local
service recovery is required; package installation success alone is insufficient.

If Host maintenance reports **Recovery storage cleanup needs attention**, use
**Review maintenance recovery** to retry. The review explains that services stay
running. Cleanup failure preserves the completed service-recovery result and blocks
new host maintenance until cleanup can be checked. Cleanup and completion replay
do not repeat package installation or reboot. Independent public recovery checks
remain a separate requirement; storage cleanup never implies those checks passed.

## Ubuntu automatic-update coordination

**Ubuntu automatic updates** on Host maintenance shows whether the native updater
is coordinated, still running, or unavailable. A running updater must finish before
host maintenance starts. Missing coordination or an overridden native service blocks
admission even if an older client still advertises a reboot capability.

The installer places `90-vidi-maintenance.conf` in the `apt-daily.service.d` and
`apt-daily-upgrade.service.d` directories under `/etc/systemd/system`. Their fixed
entry points retain the shared operation lock for the native command and defer if
another operation or durable maintenance receipt owns the host. The installer
reloads unit definitions without restarting update services. Merged systemd command
evidence and effective APT policy must validate before maintenance is enabled.

`/etc/apt/apt.conf.d/99vidi-operations-maintenance` sets
`APT::Periodic::Unattended-Upgrade` to `0`, and
`Unattended-Upgrade::Automatic-Reboot` and `Unattended-Upgrade::InstallOnShutdown`
to false. Native timers retain index/cache maintenance, while package installation
uses reviewed or scheduled Vidi maintenance with backup, service ordering and
recovery checks. Timer schedules, package holds and exclusions stay unchanged.
Automatic Vidi maintenance is initially paused: enable a reviewed schedule to
receive automatic security installation after this policy is activated. Later APT
overrides that re-enable any of these settings invalidate coordination; the guarded
native timer also refuses installation before mutation. Native shutdown-helper waiting behavior
remains intact. See [Ubuntu's update scheduling documentation](https://ubuntu.com/server/docs/how-to/software/automatic-updates/).

Local acceptance covers real Linux lock contention, recovery-owner deferral,
installer failure restoration, native Ubuntu APT configuration and systemd unit
verification. A disposable Ubuntu 24.04.4 VM also passed actual systemd service
execution, live-lock and durable-owner deferral, unchanged installed packages and
override rejection. Reboot and the complete application operating drill remain
separate acceptance requirements.

## Schedule Ubuntu maintenance

Under **Host maintenance**, **Automatic Ubuntu maintenance** lets you select
weekdays, a start time, an IANA time zone and a 30, 60, 120 or 180 minute start
window. Enable automatic security maintenance, then choose **Review maintenance
schedule**. The review shows the host, service interruption, window and next start.
Saving requires a verified passkey; enabling also requires tested recovery codes,
configured independent public probes and a fresh, ready executor with scheduling
support. A password/session-version change, disabled account, missing passkey or
exhausted recovery codes suspends the saved approval until it is reviewed again.

Enabling or editing always selects a future window, including when the current
time is already inside today's window. A time omitted by a daylight-saving change
is skipped; a repeated local time runs only once. Manager downtime does not cause
late catch-up maintenance. The manager records a skipped window and waits for the
next one. A concurrent edit requires a fresh review. If a save response is lost,
retry the same open review or refresh to read the saved configuration.

Each admitted window refreshes security indexes and package evidence. An empty
eligible plan with no required reboot completes without interrupting services.
Otherwise the run uses the reviewed maintenance workflow and records its exact
package fingerprint and start window. Checks and a fresh backup must finish
before services are stopped within the window. If the window closes before any
shutdown intent, the executor records a skip and releases prepared inputs without
stopping services. An uncertain interrupted shutdown requires recovery review.
Maintenance already underway continues through recovery even after the window
closes; the start window is not a maximum downtime guarantee.

To pause, uncheck **Enable automatic security maintenance**, review and save.
Pausing works while the host is unavailable and cancels queued work. It does not
interrupt running maintenance. **Scheduled runs** distinguishes missed windows,
inspection failures, maintenance progress and verified completion. Execution details
are in Operation history; a failed or unknown outcome uses the existing Host
maintenance recovery review. Public recovery checks remain required for success.

## Inspect independent management and verifier inputs

Open **Configuration** to inspect **Management service inputs**, including when
no hosts are registered or the application stack is unavailable. This reads the
manager's own authenticated API. The displayed origin, database-path presence and
dashboard-path presence come from the current manager process. Its standard saved
configuration is a separate observation. Monitoring entries report the configured
probe count and notification-credential presence from the manager's settings store.

Select a host and choose **Inspect Operations inputs** for its executor identity
and startup configuration. This read-only action requires sign-in but no passkey
step-up or saved recovery-code setup. A failed or uncertain inspection does not
replace missing evidence with a previous successful result. Stale and offline
observations are labelled. Origin/identity differences and different private-path
strings are reported without returning private paths or credential contents.
Matching path strings do not establish matching file contents.

For a verifier, the inventory also covers its standard environment file, lifecycle
and image inputs, plus the standard decryption-identity and public-signature-key
files. These saved values do not establish which overrides or credentials a job
used. The executor's environment is not substituted for the one-shot verifier's
loaded settings. Custom paths and unobserved job inputs remain unverified; inspect
the restore receipt and timer configuration separately. Files are read with size
limits and no-follow protections; nonregular files are refused. Unknown entries
are counted without returning their names or values.

Each input identifies its owner, type, dependencies, change workflow and when a
change takes effect. Monitoring and account changes use their existing dashboard
flows. Initial identities and installation paths belong to versioned provisioning;
origin changes require a separately reviewed passkey migration. Credential
replacement remains outside this iteration. This inventory does not add a raw
file editor or claim that file presence proves credential validity or recovery.

## Inspect configuration

Choose the production host, open **Configuration**, and run **Inspect configuration**.
Search by setting name or service, or filter by area. The inventory separates:

- Runtime file values, with substitutions and duplicate definitions left unresolved.
- Values observed in the running container environment. These are not proof of
  application-loaded configuration or provider acceptance.
- Defaults from the executor's catalog revision, plus known Compose override rules.
- Secret presence and fixed mount metadata, without secret or host-path readback.

A stopped container or failed Docker lookup is not an unset value. Refresh after
a configuration/release change; stale inspections are labelled. Thirteen editable
runtime settings are under **Edit runtime settings** and use the existing review,
deployment, health-check and previous-configuration recovery gates. The six database
pool limits use **Database connection budget** and its dedicated review above.
Other entries identify their required workflow. Dedicated provider replacement and
service-key rotation, certificate management and runner management are excluded
for this iteration. Existing account/password/passkey recovery remains available. Public
frontend build inputs stay in the existing release pipeline.

The 13 controls include the passkey display name and upstream DNS-over-HTTPS
resolver. The display name accepts 1 to 80 letters, numbers, spaces, periods,
hyphens or underscores; it does not change the passkey RP ID or origin. Resolver
addresses must use HTTPS without credentials, query parameters or fragments.

Before either general settings or pool limits replace the live file, the executor
resolves a private candidate through the actual Compose files, verifies requested
values reach their owning services, and runs preflight modes in the installed
Admin, Core and DNS images. The images must expose the `v1` configuration-preflight
contract; upgrade to the corresponding application release before using these new
write paths. Custom service commands and conflicting Compose overrides require a
separate reviewed procedure. Preflight containers use pinned local image IDs, start
no dependencies or application workers, and do not run database migrations.

The checks reject disagreeing Admin/Core school timezones, missing required Play
Integrity configuration and invalid HTTPS DNS responses. The DNS check sends a
bounded root NS query to the candidate resolver and verifies TLS, HTTP and DNS
response structure. A successful configuration check does not prove external
provider credentials are accepted. Raw candidate values and error output remain
private. Failed preflight or configuration drift retains the live file and existing
recovery material; a successful preflight continues through the existing gated
deployment. Restoring the saved configuration uses syntax validation so recovery
remains possible with older application images.

The opt-in Docker inventory acceptance test uses only disposable labelled
containers and fake material. Build `vidi-operations-backup-test:local` using the
backup test image setup, then set `VIDI_TEST_DOCKER_INVENTORY=1` when running
`services/operations/tests/test_configuration_docker.py`. The regular Operations
suite skips that test when Docker acceptance has not been explicitly enabled.

## Release-managed Operations upgrades

Initial account bootstrap, passkey enrollment, offline recovery codes and production
host registration remain interactive. Complete the native executor installation
before enabling release upgrades. `/opt/vidi` contains the bounded application
bundle, not the Operations source or installer. For the current bootstrap,
`v1.4.4` identifies exactly `52267c3af3cb489e882caa7daf98a32c64d58822`.
Use a separately transferred, reviewed source checkout for that initial setup.

After bootstrap, the normal `vMAJOR.MINOR.PATCH` GitHub release workflow pushes
one immutable Operations archive to both hosts. It never discovers releases via
a timer, and the Operations application needs no GitHub credentials or integration.
The complete release transaction is serialized across tags:

1. All verification jobs, including Operations tests, succeed.
2. Build the Operations artifact from the exact tagged Git commit and reuse the
   dashboard artifact from that workflow's verification job.
3. Upgrade the independent manager, requiring its systemd service, loopback health,
   independent HTTPS health and installed release identity to pass readiness.
4. Upgrade the production executor with the **same archive and SHA-256**. Require
   an authenticated, fresh observation for the configured registered production
   host and matching manager/executor release and full commit identities.
5. Permit the existing application image/bundle deployment and public smoke tests.
6. Repeat Operations convergence and public application API health before release
   finalization/publication.

The public `/ops/api/health` stays minimal: `status=ok` and
`production_dependency=false`. Authenticated console overview reports manager and
expected Operations release; each host observation may report its executor's
release and full commit. The console flags missing or mismatched identities.
Legacy executors omit the optional field and remain accepted by newer managers.
The host-authenticated version endpoint reveals only that host's bounded release
and freshness information. The workflow reads its token **locally on production**
from the root-only identity file; it does not export it to GitHub or the manager VM.

### GitHub configuration

Configure the protected `operations-manager` environment with these secrets:

| Secret | Purpose |
| --- | --- |
| `OPERATIONS_MANAGER_HOST` | Independent manager SSH hostname/address |
| `OPERATIONS_MANAGER_USER` | Manager deployment SSH user |
| `OPERATIONS_MANAGER_SSH_KEY` | Dedicated SSH private key |
| `OPERATIONS_MANAGER_HOST_FINGERPRINT` | Exact independently verified SSH host fingerprint |

The existing protected `production` environment continues using `PRODUCTION_HOST`,
`PRODUCTION_USER`, `PRODUCTION_SSH_KEY`, and `PRODUCTION_HOST_FINGERPRINT` for the
production executor and application. Do not point manager secrets at production.
Both environments need `OPERATIONS_ORIGIN=https://ops.vidi.ilgax.dev` and
`OPERATIONS_PRODUCTION_HOST_ID` (the existing registered production host's UUID)
as variables, or equivalent repository variables. Existing production public-origin
variables remain required. Configure noninteractive `sudo` for the trusted release
SSH identities to run the reviewed native installer and readiness checker. These
identities already constitute privileged release transport; never give the manager
service account production SSH keys or application secrets.

Operations release runners require OpenSSH client tools (`ssh`, `scp`, and
`ssh-keyscan`). The runner compares offered host keys to the configured SHA-256
fingerprint and permits only the matching key and algorithm. This avoids a server's
preferred ECDSA key conflicting with a deliberately pinned Ed25519 fingerprint.
Scanned keys are never trusted without matching the independent pin; strict host
verification remains enabled for every connection. Temporary identity/known-hosts
files are private and removed after success or failure. Remote command output is
withheld from Actions logs; inspect the host journal locally if installation fails.

### Storage, permissions and failure semantics

Runtime lives in `/opt/vidi-operations/releases/<version>/`, including a separate
virtualenv for each version. Atomic `current` and `venv` link replacement selects
the release. `/opt/vidi-operations/previous-release` records the previous successful
installation. Successful installs retain current, previous, and three older release
directories; referenced releases are never pruned. Installations are serialized by
a local lock. Source modes and caller umask cannot make installed Python/dashboard
directories or files unreadable: runtime directories are 0755 and files 0644.
Virtualenv creation uses an explicit umask, and the installer checks server import
and dashboard reads as the actual `vidi-operations` account before cutover. A root-only
`release-identities` ledger retains tag-to-manifest bindings after runtime pruning.
Secrets and state are outside releases:

- Manager: `/etc/vidi/operations.env` (protected ownership/mode retained),
  `/var/lib/vidi-operations/` (service-owned, 0700).
- Executor: `/etc/vidi/operations-executor.json` (root:root, 0600),
  `/var/lib/vidi-operations-executor/` (native systemd state directory, 0700).

The archive has a canonical manifest, release tag, full commit, per-file SHA-256
and workflow-recorded archive digest. The separate verifier is also checksum-pinned
before remote execution. Unknown, missing, duplicate, oversized, linked, traversing,
mutated or noncanonical archive entries are rejected before extraction/install.
No production source tree or secrets are included. Incoming directories are private
and removed after successful installation. Failed incoming directories are retained
for inspection; remove only the specific failed `/tmp/vidi-operations-RUN-ATTEMPT-ROLE`
directory after diagnosis, never active or previous releases.

A readiness or post-cutover setup failure restores the prior current/venv links,
systemd unit and previous-release record, restarts the prior service and checks
rollback health. Exit 70 means the upgrade failed with rollback checked; exit 71
means rollback readiness/restart failed and requires emergency investigation. An
initial installation has no previous version to restore and remains a manual setup
responsibility. A failed version directory is retained and is never overwritten;
use a new reviewed patch release after fixing it. An identical already-active
release can be rechecked on a workflow retry; different bytes cannot reuse its name.

Manager failure prevents executor and application changes. Executor failure restores
only the executor: the upgraded manager stays running, the application stays on its
old release, and the workflow fails. Application deployment retains its existing
backup/recovery/rollback rules. A final convergence failure fails release finalization
without inventing a cross-host rollback. SSH loss or host power loss during cutover
requires checking the current links, unit, and health before retrying; shell rollback
cannot execute on a powered-off host. Never roll back SQLite state blindly.

### Emergency manual upgrade when CI is unavailable

Use the same reviewed artifact and digest from a successful build where possible.
If preparing one offline, check out the exact tag, run the normal verification
suites, build the dashboard using the normal release build configuration, and run:

```bash
release=v1.4.5
commit=$(git rev-parse "refs/tags/$release^{commit}")
python3 deploy/operations/release-bundle.py pack --source . \
  --archive operations.tar --release "$release" --commit "$commit"
sha256sum deploy/operations/release-bundle.py
```

Record the printed archive and verifier digests through a trusted channel. Transfer
only `operations.tar` and the verifier over fingerprint-pinned SSH into a new private
0700 directory on the manager first. Verify the verifier's SHA-256 before executing
it, then unpack (replace the example variables with the recorded nonsecret values):

```bash
python3 release-bundle.py unpack --archive operations.tar --digest "$digest" \
  --release "$release" --commit "$commit" --destination source
sudo env VIDI_OPERATIONS_RELEASE_MANAGED=1 VIDI_OPERATIONS_COMMIT="$commit" \
  VIDI_OPERATIONS_ORIGIN=https://ops.vidi.ilgax.dev \
  bash source/deploy/install-operations.sh manager "$release"
```

Only after success, repeat verification/unpack of the **same bytes** on production
and run the installer with `executor` instead of `manager`, also supplying
`VIDI_OPERATIONS_HOST_ID` with the registered production UUID. The local checker
reads the existing root-only host identity; never paste its token into commands,
logs or workflow outputs. Require success before manually deploying the application.
After its normal smoke tests, run on production:

```bash
sudo /opt/vidi-operations/venv/bin/python \
  /opt/vidi-operations/current/services/operations/vidi_ops/operations_release.py \
  executor --release "$release" --commit "$commit" \
  --origin https://ops.vidi.ilgax.dev --host-id "$host_id" --since "$(date +%s)"
```

Then recheck the normal public application API health and remove the private incoming
artifact directories. This procedure does not enroll accounts, generate recovery
codes, register hosts, or modify the executor identity.

## Automatic reboot of a frozen production VPS

A guest that hangs cannot reboot itself, and the RackNerd panel keeps showing
it online. **Operations > Monitoring > Automatic reboot** stores the VPS's
RackNerd client API key and hash (enable the API in the RackNerd panel first;
the credentials are write-only and encrypted in the management vault).

When enabled, Operations reboots the VPS through
`https://ctrl.racknerd.com/api/client/command.php` only if all of these hold:
the production executor heartbeat is missing, every configured public probe is
failing, both for at least 10 minutes; the management host itself reaches the
internet; and RackNerd reports the VM as `online` (a VM that was shut down is
left alone). Reboots are at least 20 minutes apart and capped at three per 24
hours. A reboot raises the `system:auto-reboot` monitor state, which goes to the
independent webhook like other monitor states; blocked attempts report why.
