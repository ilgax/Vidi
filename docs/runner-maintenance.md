# Runner Maintenance V2

Runner Maintenance V2 is a host-level disk governor for self-hosted Vidi CI. It
checks disk space every 15 minutes and synchronously before each job starts. A
completed-job hook clears only the completed runner's temporary data and verified
checkout build outputs. It never restarts a GitHub runner. Deploy Core/dashboard
first, then upgrade hosts one at a time after merge.

## Host modes and thresholds

`VIDI_RUNNER_HOST_MODE=dedicated` is for hosts used only for CI. `shared` is for
personal or mixed-use hosts such as nexum. No other value is accepted.

| Mode | Routine | Pressure / warning | Critical | Job floor | Second-job floor |
| --- | --- | --- | --- | --- | --- |
| Dedicated | used ≥70% or free <12 GiB | used ≥80% or free <8 GiB | used ≥90% or free <5 GiB | free <4 GiB | free <10 GiB |
| Shared | used ≥70% or free <15 GiB | used ≥80% or free <10 GiB | used ≥90% or free <7 GiB | free <5 GiB | free <10 GiB |

Either percentage or absolute free space triggers a tier. Filesystem available
space is used, so exhausted reserved blocks count as full. Local cleanup
thresholds can be overridden in `/etc/vidi/runner-maintenance.env`; Core's alert
policy remains fixed to this table. A pre-job cleanup aims to restore 10 GiB free.
The hard job floor is separate: a job is rejected only after applicable cleanup
still leaves less than 4 GiB dedicated or 5 GiB shared. If another Worker is
already running, cleanup is skipped and a new job is rejected below 10 GiB. This
also protects nexum when personal workloads, rather than Vidi, used the disk.
The hook fails closed if its policy, registry, lock or disk measurement is unsafe.

## Exact deletion boundary

All Docker commands operate on Docker's unused objects. V2 never runs
`docker system prune`, deletes daemon storage, deletes `_actions` or `_update`,
or sweeps `/tmp`, `/var/tmp`, user caches or Android SDK files.

| Tier | Dedicated CI host | Shared host |
| --- | --- | --- |
| Routine | Unused builder cache, images, stopped containers and networks older than 72h; unused Vidi-labeled ephemeral volumes; old runner `_temp` entries and `_diag` files; journal bounded to 500 MB when pressure cleanup runs | Only unused Vidi-labeled images, containers, networks and volumes; old registered-runner `_temp` entries and `_diag` files |
| Pressure | Routine operations at 24h Docker age; trim recognized toolcache versions | Routine label-filtered Docker operations; trim recognized toolcache versions |
| Critical | All unused builder cache, images, stopped containers and networks; labeled volumes; aggressive recognized toolcache trim | Only label-filtered unused Docker objects and aggressive runner-owned cache trim |

The one Docker ownership label is `vidi.ci.ephemeral=true`. It means maintenance
may delete the resource once Docker considers it unused. Named volumes are
included only with this filter. Production volumes never get the label. CI
Compose test containers, networks and disposable volumes carry it; loaded CI
images carry it and are removed by an `if: always()` step after Trivy scanning.
Existing unlabeled CI volumes on shared hosts require a separate, reviewed manual
cleanup; V2 intentionally leaves them alone.

Only roots in `/etc/vidi/runner-maintenance.runners` are eligible for path
cleanup or measurement. `_work/_temp` entries older than 24h and `_diag` entries
older than 14 days are removed without removing their parent directories. At
pressure, `_work/_tool` keeps the newest two complete versions of Python, go,
and node, plus the newest complete Java_Zulu_jdk version. Critical keeps one
complete version per recognized family. A version requires paired architecture
directory and `.complete` marker. Unknown families and malformed layouts remain.
`_work/_update` is measured and reported but never automatically deleted.

The completed-job hook holds the host interlock and accepts `RUNNER_TEMP` only
at a registered root's `_work/_temp`. `GITHUB_WORKSPACE` must be the expected
`_work/<repo>/<repo>` checkout with an actual `.git` directory and matching Git
top-level path before `git clean -ffdx` runs. It keeps the checkout directory.
Symlinked path components and outside paths are rejected. Post-job hygiene
failure is bounded and does not overwrite runner configuration.

## Locks and multi-runner behavior

`maintenance.lock` is a root-owned mode 0600 singleton for a full timer run.
`host.lock` is a root-owned mode 0644 admission gate shared by all registered
runners. Timer cleanup and pre-job admission hold it exclusively for disk
measurement, worker/registration checks, cleanup and final measurement, then
release it before workflow steps. Docker pruning is never killed midway: a
daemon-side prune might otherwise continue after the gate opens. The timer's
existing process guard verifies the registered hooks and listeners; active jobs
or uncertain registration defer cleanup. Reporting and read-only diagnostics do
not hold the host gate. Register every runner using the same Docker daemon and
PID namespace. The installer never stops a listener or worker itself.

## Install or upgrade

Prerequisites: Linux, systemd, Docker daemon and CLI, Bash, Python 3, `flock`,
GNU `df`/`du`, `timeout`, and `journalctl` on dedicated hosts. Use a reviewed
post-merge checkout. Wait for jobs to finish, stop every runner service on the
host, and confirm `pgrep -af 'Runner.Listener|Runner.Worker'` returns no runner.
The installer refuses any remaining listener or worker. Do not run it on a live
job.

```bash
sudo bash deploy/install-runner-maintenance.sh --host-mode dedicated /opt/actions-runner
# Shared host:
sudo bash deploy/install-runner-maintenance.sh --host-mode shared /opt/actions-runner
# Two runners sharing one daemon:
sudo bash deploy/install-runner-maintenance.sh --host-mode dedicated \
  /opt/actions-runner /opt/actions-runner-medium
```

`--host-mode` is required on first V2 install or V1 migration. An ordinary
upgrade preserves a stored valid mode; changing mode requires the explicit
option. Untouched V1 `75/80/90/75/168h` defaults migrate to V2 defaults;
operator overrides remain. Runner `.env` lines unrelated to hooks remain. A
conflicting custom start or completed hook is rejected. Hook, config, policy
and registry replacements are staged and rolled back on recoverable I/O failure.
The existing lock inodes are preserved. The installer loads systemd units but
does not enable the timer until the canary operator inspects the first run.

Edit `/etc/vidi/runner-maintenance.env` with `sudoedit`. Keep it root-owned,
mode 0600. Use one stable host name per host, including multi-runner hosts:

```ini
VIDI_RUNNER_NAME=cynicalvm
VIDI_RUNNER_HOST_MODE=dedicated
VIDI_RUNNER_DISK_PATH=/
VIDI_RUNNER_CLEANUP_THRESHOLD=70
VIDI_RUNNER_WARNING_THRESHOLD=80
VIDI_RUNNER_CRITICAL_THRESHOLD=90
VIDI_RUNNER_RESOLVE_THRESHOLD=70
VIDI_RUNNER_CLEANUP_FREE_GIB=12
VIDI_RUNNER_WARNING_FREE_GIB=8
VIDI_RUNNER_CRITICAL_FREE_GIB=5
VIDI_RUNNER_ADMISSION_FREE_GIB=4
VIDI_RUNNER_CONCURRENT_ADMISSION_FREE_GIB=10
VIDI_RUNNER_CACHE_MAX_AGE=72h
VIDI_RUNNER_DIAG_MAX_AGE=336h
VIDI_RUNNER_TEMP_MAX_AGE=24h
VIDI_RUNNER_HEALTH_URL=https://vidi.example.com/api/internal/runner-health
VIDI_RUNNER_HEALTH_KEY=SET_USING_A_SECRET_MANAGER
```

For shared mode, free-space defaults are `15/10/7/5` GiB. The start hook reads
only `/etc/vidi/runner-maintenance.policy` (mode 0644), containing no health
secret. The root timer refreshes it atomically from the private environment
file. After changing thresholds, run the maintenance service and `--doctor`
before admitting another job. The two installed hook values are exactly:

```ini
ACTIONS_RUNNER_HOOK_JOB_STARTED=/usr/local/lib/vidi/runner-job-start.sh
ACTIONS_RUNNER_HOOK_JOB_COMPLETED=/usr/local/lib/vidi/runner-job-completed.sh
```

The read-only `sudo /usr/local/lib/vidi/runner-maintenance.sh --doctor` reports
mode, disk state, timer, hooks, registry, runtime, locks, Docker, reporting
configuration and bounded work/tool/update/diagnostic/Docker/journal sizes. It
never prints the health key or sends a heartbeat. It exits nonzero while the
timer is still disabled or the public policy has not yet been refreshed after
editing config; both are expected at the preliminary canary check.
After inspecting the first manual service run, enable the timer and repeat
doctor until `Result: HEALTHY`.

## Core reporting and missing heartbeat

Set `RUNNER_HEALTH_AUTH_KEY` in production Core secret provisioning and the same
secret as `VIDI_RUNNER_HEALTH_KEY` on each host. At least 32 characters are
required. Set `RUNNER_HEALTH_EXPECTED_HOSTS` in production configuration after
Core's migration is deployed. Current fleet example:

```ini
RUNNER_HEALTH_EXPECTED_HOSTS=racknerd-b91a97f,racknerd-33b2875,cynicalvm,nexum
```

Core accepts both current V1 reports and V2 `schema_version=2` reports during
the staged rollout. V2 sends fixed, bounded fields for filesystem, registered
runner count, runner work/tool/update/diagnostic usage, Docker total/reclaimable,
journal usage and cleanup reclaimed bytes. Unavailable measurements use `null`
plus `unavailable`, never fake zero. It transmits no category path or raw Docker
output. Reporting uses HTTPS without URL credentials or query strings, follows
no redirect, bypasses environment proxies and does not print the key. Reporting
failure never disables local disk protection.

Core derives pressure severity from fixed mode thresholds. A watch reading does
not open a new incident or resolve an active one; only fully healthy does.
Missing maintenance heartbeats are a separate DEV/system warning after more
than 45 minutes. Expected-host enrollment is persisted across Core restarts;
removal from the expected list resolves the missing condition. A valid next
report resolves it. This says nothing definite about GitHub runner online
state: the host, timer, installation or reporting path may be down. Teachers
cannot see either system incident.

## Canary rollout after merge

Deploy the Core/dashboard V2 release and its `runner_health_expectations_20260925`
migration first. Provision `RUNNER_HEALTH_AUTH_KEY` and the expected-host list
above. Obtain the reviewed merged checkout on each runner host manually over
SSH. Do not copy a live worktree into a running Actions workspace.

For **each stage**, wait until its jobs finish. Stop every runner listener
listed for that host, verify no `Runner.Listener` or `Runner.Worker` remains,
run the listed installer, and set `VIDI_RUNNER_NAME` to the exact host name in
the private config. Run preliminary `--doctor`; it may report only the disabled
timer. Start the service once, inspect its journal and free space, enable and
verify the timer, rerun doctor, restart all runner services, run/observe CI and
confirm GitHub logs show both job hooks. Move to the next host only then.

Common commands after the host-specific stop/install below:

```bash
pgrep -af 'Runner.Listener|Runner.Worker' || true
sudoedit /etc/vidi/runner-maintenance.env
sudo /usr/local/lib/vidi/runner-maintenance.sh --doctor
sudo systemctl start vidi-runner-maintenance.service
sudo journalctl -u vidi-runner-maintenance.service -n 80 --no-pager
df -h /
sudo systemctl enable --now vidi-runner-maintenance.timer
systemctl status vidi-runner-maintenance.timer --no-pager
sudo /usr/local/lib/vidi/runner-maintenance.sh --doctor
```

1. **racknerd-b91a97f**, 40 GB, dedicated, Vidi Light:

   ```bash
   cd /opt/actions-runner && sudo ./svc.sh stop
   cd /path/to/reviewed/Vidi
   sudo bash deploy/install-runner-maintenance.sh --host-mode dedicated /opt/actions-runner
   # After the common verification commands:
   cd /opt/actions-runner && sudo ./svc.sh start
   ```

2. **racknerd-33b2875**, 40 GB, dedicated, Vidi Light Fast:

   ```bash
   cd /opt/actions-runner && sudo ./svc.sh stop
   cd /path/to/reviewed/Vidi
   sudo bash deploy/install-runner-maintenance.sh --host-mode dedicated /opt/actions-runner
   # After the common verification commands:
   cd /opt/actions-runner && sudo ./svc.sh start
   ```

3. **cynicalvm**, 50 GB, dedicated, Vidi Medium and Vidi Runner:

   ```bash
   cd /opt/actions-runner && sudo ./svc.sh stop
   cd /opt/actions-runner-medium && sudo ./svc.sh stop
   cd /path/to/reviewed/Vidi
   sudo bash deploy/install-runner-maintenance.sh --host-mode dedicated \
     /opt/actions-runner /opt/actions-runner-medium
   # After the common verification commands:
   cd /opt/actions-runner && sudo ./svc.sh start
   cd /opt/actions-runner-medium && sudo ./svc.sh start
   ```

4. **nexum**, 60 GB, shared/personal, Vidi Heavy, already has the V1 start
   hook. Treat its current 99% disk pressure as urgent, but preserve personal
   workloads. V2 may clean only registered runner paths and labeled unused
   Docker objects. If it cannot reach 5 GiB free, the start hook blocks new
   jobs. Review personal storage separately with the host owner.

   ```bash
   cd /opt/actions-runner && sudo ./svc.sh stop
   cd /path/to/reviewed/Vidi
   sudo bash deploy/install-runner-maintenance.sh --host-mode shared /opt/actions-runner
   # Set VIDI_RUNNER_NAME=nexum; then run the common verification commands.
   cd /opt/actions-runner && sudo ./svc.sh start
   ```

## Retirement, disablement and full-disk recovery

To retire one of several runners, wait for jobs, stop **all** listeners on its
host, then run `sudo bash deploy/install-runner-maintenance.sh --remove-runner
/opt/retired-runner`. This removes the exact two Vidi hook lines and only that
registration. Ordinary installation never silently retires a missing root.
The last runner cannot be retired with this option.

To disable maintenance, run `sudo systemctl disable --now
vidi-runner-maintenance.timer` and wait for any service run to finish. For full
uninstall, stop all runners, remove the exact two Vidi hook lines from each
registered `.env`, remove the service/timer and installed runtime only after
both locks are idle, then `systemctl daemon-reload`. Do not unlink or recreate
a held lock. Preserve the config, registry and keys until manually reviewed.

When the root disk is already full, first stop new CI admissions and finish or
stop jobs through the normal runner process. Inspect `df -h /`, `docker system
df`, registered `_work` sizes and journal usage. Do not delete Docker daemon
directories, unknown volumes or `_update`. Reclaim known disposable resources
manually according to the host mode; on a shared host, coordinate non-CI disk
usage with its owner. Restore enough free space to run the installer and timer,
then verify doctor and the first accepted health report. Disk space returning
does not itself restart a crashed runner listener; start its service manually
after verifying the host. V2 intentionally adds no auto-restart or remote
updater.
