#!/usr/bin/env bash
set -Eeuo pipefail

release=${1:?usage: install-backup-runtime.sh vX.Y.Z}
if [[ ! "$release" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Release must be a v-prefixed MAJOR.MINOR.PATCH tag" >&2
  exit 64
fi

repo_root=${VIDI_ROOT:-/opt/vidi}
systemd_dir="$repo_root/deploy/systemd"

required=(
  "$repo_root/deploy/run-backup.sh"
  "$systemd_dir/vidi-backup.service"
  "$systemd_dir/vidi-backup.timer"
  "$systemd_dir/vidi-backup-watchdog.service"
  "$systemd_dir/vidi-backup-watchdog.timer"
  "$systemd_dir/vidi-backup-request.service"
  "$systemd_dir/vidi-backup-request.timer"
)
for path in "${required[@]}"; do
  [[ -s "$path" ]] || {
    echo "Missing staged backup runtime file: $path" >&2
    exit 66
  }
done

chmod 0755 "$repo_root/deploy/run-backup.sh"
for unit in "$systemd_dir"/*.service "$systemd_dir"/*.timer; do
  case "${unit##*/}" in
    vidi-backup.service|vidi-backup.timer|vidi-backup-watchdog.service|vidi-backup-watchdog.timer|vidi-backup-request.service|vidi-backup-request.timer)
      install -m 0644 "$unit" "/etc/systemd/system/${unit##*/}"
      ;;
  esac
done

systemctl daemon-reload
systemctl enable --now vidi-backup.timer vidi-backup-watchdog.timer vidi-backup-request.timer
