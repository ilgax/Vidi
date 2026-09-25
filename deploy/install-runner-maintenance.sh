#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
[[ $# -gt 0 ]] || { echo 'Usage: install-runner-maintenance.sh [--host-mode dedicated|shared] RUNNER_DIR... | --remove-runner RUNNER_DIR' >&2; exit 64; }
[[ $EUID -eq 0 || -n ${DESTDIR:-} ]] || { echo 'Run this installer as root' >&2; exit 77; }
source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# DESTDIR supports packaging and isolated installer tests. Never starts services
# for a staged installation.
dest=${DESTDIR:-}
operation=--install
host_mode=-
if [[ $1 == --remove-runner ]]; then
  [[ $# -eq 2 ]] || { echo '--remove-runner requires exactly one runner directory' >&2; exit 64; }
  operation=--remove-runner
  shift
elif [[ $1 == --host-mode ]]; then
  [[ $# -ge 3 && ( $2 == dedicated || $2 == shared ) ]] || { echo 'Select --host-mode dedicated or shared and provide a runner root' >&2; exit 64; }
  host_mode=$2
  shift 2
elif [[ $1 == --* ]]; then
  echo 'Unknown installer option' >&2
  exit 64
fi
registry="$dest/etc/vidi/runner-maintenance.runners"
config="$dest/etc/vidi/runner-maintenance.env"
policy="$dest/etc/vidi/runner-maintenance.policy"
for command in python3 flock docker df du timeout systemctl; do
  command -v "$command" >/dev/null || { echo "Missing prerequisite: $command" >&2; exit 69; }
done
for file in runner-maintenance.sh runner-maintenance-v2.py runner-job-start.sh runner-job-completed.sh runner-job-guard.py systemd/vidi-runner-maintenance.service systemd/vidi-runner-maintenance.timer; do
  [[ -s "$source_dir/$file" && -r "$source_dir/$file" ]] || { echo 'Missing required runtime file' >&2; exit 66; }
done
# Validate every runner and existing registry before staging any runtime/hooks.
if [[ "$operation" == --install ]]; then
  python3 "$source_dir/runner-job-guard.py" --validate --install "$registry" --config "$config" "$policy" "$host_mode" "$@"
else
  python3 "$source_dir/runner-job-guard.py" --validate "$operation" "$registry" "$@"
fi
install -d -m 0755 "$dest/usr/local/lib/vidi" "$dest/etc/vidi" "$dest/etc/systemd/system" "$dest/var/lib/vidi-runner-maintenance"
# Preserve both lock inodes. host.lock remains compatible with the old hook and
# old maintenance process; taking both locks also serializes runtime upgrades.
for lock in maintenance.lock host.lock; do
  path="$dest/var/lib/vidi-runner-maintenance/$lock"
  [[ ! -L "$path" ]] || { echo 'Lock must not be a symlink' >&2; exit 65; }
  if [[ ! -e "$path" ]]; then
    (set -o noclobber; : > "$path")
  fi
done
chmod 0600 "$dest/var/lib/vidi-runner-maintenance/maintenance.lock"
chmod 0644 "$dest/var/lib/vidi-runner-maintenance/host.lock"
exec 9<"$dest/var/lib/vidi-runner-maintenance/maintenance.lock"
flock --nonblock 9 || { echo 'Maintenance or another installer is running' >&2; exit 75; }
exec 8<"$dest/var/lib/vidi-runner-maintenance/host.lock"
flock --nonblock 8 || { echo 'The job gate is busy' >&2; exit 75; }
if [[ "$operation" == --remove-runner ]]; then
  python3 "$source_dir/runner-job-guard.py" "$operation" "$registry" "$@"
  echo 'Runner explicitly retired; other registrations preserved.'
  exit 0
fi
for script in runner-maintenance.sh runner-maintenance-v2.py runner-job-start.sh runner-job-completed.sh runner-job-guard.py; do
  install -m 0755 "$source_dir/$script" "$dest/usr/local/lib/vidi/$script"
done
for unit in vidi-runner-maintenance.service vidi-runner-maintenance.timer; do
  install -m 0644 "$source_dir/systemd/$unit" "$dest/etc/systemd/system/$unit"
done
# Runtime, locks, configuration and units now exist. Revalidate before committing
# hook/registry changes. Canary operators enable the timer after the first
# manual service run has been inspected.
python3 "$source_dir/runner-job-guard.py" --install "$registry" --config "$config" "$policy" "$host_mode" "$@"
if [[ -z "$dest" ]]; then
  systemctl daemon-reload
fi
echo 'Installed. Configure /etc/vidi/runner-maintenance.env, run the service once, then enable the timer and restart runners.'
