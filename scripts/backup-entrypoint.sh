#!/usr/bin/env bash
set -Eeuo pipefail

state_dir=${BACKUP_STATE_DIR:-/var/lib/vidi-backup}

mkdir -p "$state_dir" /restore-output
chown -R 1000:1000 "$state_dir"
chown -R 1000:1000 /restore-output 2>/dev/null || true

exec gosu 1000:1000 "$@"
