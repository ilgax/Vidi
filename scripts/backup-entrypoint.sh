#!/usr/bin/env bash
set -Eeuo pipefail

state_dir=${BACKUP_STATE_DIR:-/var/lib/vidi-backup}
export HOME=${BACKUP_HOME:-$state_dir}
export XDG_CONFIG_HOME=${XDG_CONFIG_HOME:-$state_dir/.config}

mkdir -p "$state_dir" "$XDG_CONFIG_HOME" /restore-output
chown -R 1000:1000 "$state_dir"
chown -R 1000:1000 /restore-output 2>/dev/null || true

exec setpriv --reuid=1000 --regid=1000 --clear-groups "$@"
