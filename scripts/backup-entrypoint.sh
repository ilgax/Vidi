#!/usr/bin/env bash
set -Eeuo pipefail

state_dir=${BACKUP_STATE_DIR:-/var/lib/vidi-backup}
run_uid=${BACKUP_RUN_UID:-1000}
run_gid=${BACKUP_RUN_GID:-1000}
export HOME=${BACKUP_HOME:-$state_dir}
export XDG_CONFIG_HOME=${XDG_CONFIG_HOME:-$state_dir/.config}

mkdir -p "$state_dir" "$XDG_CONFIG_HOME" /restore-output
if [ "$(id -u)" -ne 0 ]; then
    [ -w "$state_dir" ] || {
        printf 'backup state directory is not writable by uid %s: %s\n' "$(id -u)" "$state_dir" >&2
        exit 1
    }
    exec "$@"
fi

chown -R "$run_uid:$run_gid" "$state_dir"
chown -R "$run_uid:$run_gid" /restore-output 2>/dev/null || true

exec setpriv --reuid="$run_uid" --regid="$run_gid" --clear-groups "$@"
