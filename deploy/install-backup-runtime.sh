#!/usr/bin/env bash
set -Eeuo pipefail

release=${1:?usage: install-backup-runtime.sh vX.Y.Z}
if [[ ! "$release" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "Release must be a v-prefixed MAJOR.MINOR.PATCH tag" >&2
  exit 64
fi

base="https://raw.githubusercontent.com/ilgax/Vidi/${release}"
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

files=(
  deploy/run-backup.sh
  deploy/systemd/vidi-backup.service
  deploy/systemd/vidi-backup.timer
  deploy/systemd/vidi-backup-watchdog.service
  deploy/systemd/vidi-backup-watchdog.timer
  deploy/systemd/vidi-backup-request.service
  deploy/systemd/vidi-backup-request.timer
)

for path in "${files[@]}"; do
  curl -fsSL "$base/$path" -o "$tmp/${path##*/}"
done

install -d -m 0755 /opt/vidi/deploy
install -m 0755 "$tmp/run-backup.sh" /opt/vidi/deploy/run-backup.sh
for unit in "$tmp"/*.service "$tmp"/*.timer; do
  install -m 0644 "$unit" "/etc/systemd/system/${unit##*/}"
done

systemctl daemon-reload
systemctl enable --now vidi-backup.timer vidi-backup-watchdog.timer vidi-backup-request.timer
