#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
[[ $# -gt 0 ]] || { echo 'Usage: install-runner-maintenance.sh /path/to/actions-runner [additional runner directories...]' >&2; exit 64; }
[[ $EUID -eq 0 || -n ${DESTDIR:-} ]] || { echo 'Run this installer as root' >&2; exit 77; }
source_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
# DESTDIR supports packaging and isolated installer tests. Never starts services
# for a staged installation.
dest=${DESTDIR:-}
for command in python3 flock docker df du timeout systemctl; do
  command -v "$command" >/dev/null || { echo "Missing prerequisite: $command" >&2; exit 69; }
done
install -d -m 0755 "$dest/usr/local/lib/vidi" "$dest/etc/vidi" "$dest/etc/systemd/system" "$dest/var/lib/vidi-runner-maintenance"
python3 "$source_dir/runner-job-guard.py" --install "$dest/etc/vidi/runner-maintenance.runners" "$@"
for script in runner-maintenance.sh runner-job-start.sh runner-job-guard.py; do
  install -m 0755 "$source_dir/$script" "$dest/usr/local/lib/vidi/$script"
done
# Preserve the lock inode on upgrades, including while a hook holds it.
if [[ ! -e "$dest/var/lib/vidi-runner-maintenance/host.lock" ]]; then
  (set -o noclobber; : > "$dest/var/lib/vidi-runner-maintenance/host.lock")
fi
chmod 0644 "$dest/var/lib/vidi-runner-maintenance/host.lock"
config="$dest/etc/vidi/runner-maintenance.env"
if [[ ! -e "$config" ]]; then
  (set -o noclobber; cat > "$config" <<'ENV'
# Root-owned systemd EnvironmentFile. Set the stable runner name and work dir.
VIDI_RUNNER_NAME=
VIDI_RUNNER_WORK_DIR=
VIDI_RUNNER_DISK_PATH=/
VIDI_RUNNER_CLEANUP_THRESHOLD=75
VIDI_RUNNER_WARNING_THRESHOLD=80
VIDI_RUNNER_CRITICAL_THRESHOLD=90
VIDI_RUNNER_RESOLVE_THRESHOLD=75
VIDI_RUNNER_CACHE_MAX_AGE=168h
VIDI_RUNNER_HEALTH_URL=
VIDI_RUNNER_HEALTH_KEY=
ENV
  )
fi
chmod 0600 "$config"
for unit in vidi-runner-maintenance.service vidi-runner-maintenance.timer; do
  install -m 0644 "$source_dir/systemd/$unit" "$dest/etc/systemd/system/$unit"
done
if [[ -z "$dest" ]]; then
  systemctl daemon-reload
  systemctl enable --now vidi-runner-maintenance.timer
fi
echo 'Installed. Configure /etc/vidi/runner-maintenance.env and restart your runner services.'
