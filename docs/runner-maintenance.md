# Runner disk-pressure protection

The watchdog checks the root filesystem every 15 minutes and about five minutes
after boot. It works on standalone Linux Docker Actions runners without an
`/opt/vidi` checkout. Each host reports a stable runner identity through Core's
Alerts v2 source receipts and incident lifecycle. There is no missing-runner
detector or separate notification service.

| Filesystem usage | Action |
| --- | --- |
| Below 75% | No Docker cleanup; report healthy and resolve an existing incident. |
| At least 75% | When idle, prune aged unused Docker objects, then measure again. |
| 75–79% after cleanup | Do not open an incident. Keep an existing incident active until below 75%. |
| 80–89% after cleanup | One DEV/system warning with attention and normal DEV push delivery. |
| At least 90% after aged cleanup | When idle, prune unused resources without the age filter and remeasure. Still at least 90% means critical; otherwise use the new reading. |

Cleanup from 92% to 70% reports healthy, never critical. Repeated reports update
one incident per runner; warning-to-critical escalation uses the normal DEV push
policy. Teachers cannot access these system incidents. Filesystem `df` usage is
authoritative, including reserved blocks; `docker system df` is not used.

## Deletion and job safety

The **only deletion commands** are:

```bash
docker builder prune -af --filter "until=168h"
docker image prune -af --filter "until=168h"
docker container prune -f --filter "until=168h"
```

Aggressive cleanup uses these same three commands without `--filter`. Docker
decides which objects are unused. Stopped containers and their writable layers
must be disposable on these dedicated CI hosts. Do not install on hosts that
store persistent data in stopped containers' writable layers. Conservative
container cleanup also uses the seven-day filter.

**Docker volumes are never pruned**, including anonymous, named and local volumes.
The watchdog never uses `docker system prune`, deletes daemon directories, clears
`/var/lib/docker` or `/var/lib/containerd`, or removes workspace files. Docker
errors only become bounded diagnostic statuses; there is no deletion fallback.
Custom Buildx builders and external toolchain caches are not swept by this feature.

The configured `_work` directory is measured read-only with `du` and a bounded
measurement time. Its path is never reported. Failed measurements are `null` /
`unavailable`, not zero. DEV diagnostics expose workspace bytes for investigating
unusually large workspaces later; there is no workspace deletion.

Maintenance holds a root-only singleton `flock` on
`/var/lib/vidi-runner-maintenance/maintenance.lock` (mode `0600`) throughout the
run, including workspace measurement and reporting. After the initial disk
measurement reaches the cleanup threshold, it takes the separate exclusive job
gate `/var/lib/vidi-runner-maintenance/host.lock` (mode `0644`) and remeasures.
If usage has fallen below the cleanup threshold, it skips cleanup. The synchronous
`ACTIONS_RUNNER_HOOK_JOB_STARTED` hook takes a shared lock before admitting a job.
While holding the exclusive lock, maintenance verifies registered hooks and scans
host processes. An existing `Runner.Worker` defers cleanup; a newly assigned job
waits at its hook until cleanup and the final disk measurement finish. The gate
is released before workspace measurement and health reporting: slow diagnostics
or reporting cannot delay jobs, while the singleton still prevents overlap.
Healthy checks never acquire the job gate. This closes the idle-check/start
race. Unknown listeners, missing hooks or unreadable process information defer
cleanup with `guard_unavailable`. Measurements/reporting continue when deferred.

The interlock uses GitHub's [synchronous pre-job hook](https://docs.github.com/en/actions/how-tos/manage-runners/self-hosted-runners/run-scripts).
Cleanup follows Docker's [unused-object pruning semantics](https://docs.docker.com/engine/manage-resources/pruning/).

Register **every runner sharing this Docker daemon**, including runners added
later. All must run as host processes in the same PID namespace. Containerized
runner controllers are not supported by this interlock. Do not override/remove
the hook while the timer is enabled. Existing custom pre-job hooks are rejected
rather than overwritten; integrating a custom hook requires a reviewed wrapper
and corresponding guard configuration before enabling cleanup.

Docker pruning is intentionally not killed on a timeout: killing its client can
leave daemon-side cleanup running after a job gate opens. A hung Docker command
keeps the gate held and the maintenance service running. Investigate the daemon
before manually stopping maintenance or admitting more jobs.

## Install

Prerequisites: Linux, systemd, Docker CLI/daemon, Bash, Python 3, `flock`, GNU
`df`/`du`/`timeout`. Download or check out the reviewed release anywhere on the host.
Wait for jobs to finish and stop each runner using its existing `svc.sh stop`.
The installer refuses hook changes while **any** listener or worker is running;
it never kills jobs or stops runners for you.

```bash
cd /path/to/reviewed/Vidi
sudo bash deploy/install-runner-maintenance.sh /opt/actions-runner
# Multiple runners sharing a daemon: pass every installation directory.
# sudo bash deploy/install-runner-maintenance.sh /opt/runner-a /opt/runner-b
sudoedit /etc/vidi/runner-maintenance.env
```

Set these values in the root-owned, mode `0600` systemd environment file:

```ini
VIDI_RUNNER_NAME="My Linux Runner"
VIDI_RUNNER_WORK_DIR=/opt/actions-runner/_work
VIDI_RUNNER_DISK_PATH=/
VIDI_RUNNER_CLEANUP_THRESHOLD=75
VIDI_RUNNER_WARNING_THRESHOLD=80
VIDI_RUNNER_CRITICAL_THRESHOLD=90
VIDI_RUNNER_RESOLVE_THRESHOLD=75
VIDI_RUNNER_CACHE_MAX_AGE=168h
VIDI_RUNNER_HEALTH_URL=https://panel.umitylmz.com/api/internal/runner-health
VIDI_RUNNER_HEALTH_KEY=PASTE_THE_DEDICATED_KEY_HERE
```

Use a unique stable host name (1–80 ASCII letters/digits/spaces/`.`/`_`/`-`, starting
with a letter/digit and no trailing space). It need not be `Vidi Heavy`. Changing
the name creates a different identity. For multiple runners on a host, select one
host identity and representative `_work` directory; every runner joins the same
interlock. Local thresholds are configurable; Core owns the fixed 80/90/75 alert
policy, so keep the defaults for matching behavior.

The installer copies scripts into `/usr/local/lib/vidi`, units into
`/etc/systemd/system`, and enables the timer. It preserves existing maintenance
configuration and other runner `.env` settings. It validates all runners first,
installs runtime files, locks, configuration and units before committing hooks
and the registry, and enables the timer only after success. Recoverable hook-write
failures roll back earlier runner changes; keep runners stopped if rollback itself
fails and recover the reported `.vidi-runner-*` backup files locally.

It preserves both lock inodes on upgrades. The existing `host.lock` remains the
job gate, so upgrading from the original single-lock version requires no hook
path change. Re-run with idle, stopped runners to upgrade; a busy maintenance
process causes the installer to refuse until it finishes. Then start each runner
with its normal `svc.sh start` to load the hook.

## Retire one registered runner

Wait for jobs to finish and stop **all** host runner services, then explicitly
remove the retired installation from the registry:

```bash
sudo bash deploy/install-runner-maintenance.sh --remove-runner /opt/retired-runner
```

This removes only that registration and the exact Vidi pre-job hook line from
its `.env`, preserving unrelated settings, custom hooks and other runners. It
also supports a registered directory that has already been deleted. Normal
installation remains additive: a missing registered directory blocks cleanup
and is never silently retired. Unknown runner paths are rejected. Restart only
the remaining runner services after success; do not run an unregistered runner
alongside maintenance. Removing the last runner is refused: use full uninstall
below instead. If necessary, update the representative work directory in the
maintenance configuration; preserve the stable reporting identity for the host.

## Configure Core once

Generate a dedicated secret in your secure provisioning flow:

```bash
openssl rand -hex 32
```

Save it as `RUNNER_HEALTH_AUTH_KEY` in the production Compose environment/secret
provisioning used for Core. Protect the file with mode `0600`; do not commit the
key or put it in command arguments/logs. Recreate Core through the normal
deployment process to load the key. Deploy the updated proxy too: only the exact
ingestion route is forwarded to Core. Put the same key in
`VIDI_RUNNER_HEALTH_KEY` on the runner using `sudoedit` or your secret manager.
Rotate both sides together. This key is independent of DNS proxy auth, NanoMDM,
user JWTs and device credentials.

The optional Compose value defaults to empty. No key (or a key shorter than 32
characters) returns 503 without ingestion; bad auth returns 401. The endpoint
accepts only a strictly validated 4 KiB runner-health object. Arbitrary incident
types, audience, actions and unknown fields are rejected. Observations must be
within the past 30 minutes and at most two minutes into the future. Keep clocks
synchronized. Equal/older timestamps are acknowledged without changing current
state, even after recovery.

Use **HTTPS** with a valid certificate. The watchdog rejects HTTP, credentials or
query strings in URLs, follows no redirects, bypasses environment proxies and
sends the key only in the Authorization header. Response bodies/raw Docker output
are never logged or stored in evidence. Reporting failures do not prevent local
cleanup; the next timer sends a fresh reading. No historical reports accumulate.

## Verify and operate

```bash
systemctl status vidi-runner-maintenance.timer
systemctl list-timers vidi-runner-maintenance.timer
sudo systemctl start vidi-runner-maintenance.service
journalctl -u vidi-runner-maintenance.service
df -h /
```

Expect `state=healthy` and no cleanup below 75%. The journal exposes only bounded
state/percentage/cleanup/workspace diagnostics. Look for `Runner health
observation accepted`. Persistent pressure appears in DEV **System alerts** with
free bytes, workspace size and cleanup results. `job_active` waits for the next
idle check without hiding disk pressure. For `guard_unavailable`, verify runner
registration, hook configuration and listener environment.

## Disable or uninstall

```bash
sudo systemctl disable --now vidi-runner-maintenance.timer
systemctl status vidi-runner-maintenance.service
```

Disabling the timer does not interrupt an in-progress service. Let it finish
before removing runtime files. Leaving the hook and both locks installed is safe.
For full uninstall, wait for jobs, stop all runner services, remove only the
`ACTIONS_RUNNER_HOOK_JOB_STARTED=/usr/local/lib/vidi/runner-job-start.sh` line from
each registered runner's `.env`, then restart runners. Remove the two maintenance
unit files and three installed runtime files; run `systemctl daemon-reload`.
Keep or securely remove its config, registry and lock directory only after no
process can hold either lock. Never unlink/recreate a lock while maintenance or
a hook is running. This deletes no Docker/workspace data. To retire
reporting, remove Core's dedicated secret through provisioning and redeploy Core.
