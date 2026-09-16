#!/usr/bin/env bash
set -Eeuo pipefail

state_dir=${BACKUP_STATE_DIR:-/var/lib/vidi-backup}
run_uid=${BACKUP_RUN_UID:-1000}
run_gid=${BACKUP_RUN_GID:-1000}
secret_stage_dir=${BACKUP_SECRET_STAGE_DIR:-/tmp/vidi-backup-secrets}
export HOME=${BACKUP_HOME:-$state_dir}
export XDG_CONFIG_HOME=${XDG_CONFIG_HOME:-$state_dir/.config}

if [ "$(id -u)" -ne 0 ]; then
    mkdir -p "$state_dir" "$XDG_CONFIG_HOME" /restore-output
    [ -w "$state_dir" ] || {
        printf 'backup state directory is not writable by uid %s: %s\n' "$(id -u)" "$state_dir" >&2
        exit 1
    }
    exec "$@"
fi

mkdir -p "$state_dir" /restore-output
chown "$run_uid:$run_gid" "$state_dir"

stage_file() {
    local env_name=$1
    local source=$2
    local target_name=$3

    [ -n "$source" ] || return 0
    [ -e "$source" ] || return 0

    local target="$secret_stage_dir/$target_name"
    install -m 0600 "$source" "$target"
    chown "$run_uid:$run_gid" "$target"
    export "$env_name=$target"
}

rm -rf -- "$secret_stage_dir"
mkdir -m 0700 "$secret_stage_dir"

stage_file BACKUP_ENV_FILE "${BACKUP_ENV_FILE:-/recovery/.env}" recovery.env
stage_file BACKUP_FCM_FILE "${BACKUP_FCM_FILE:-/recovery/fcm_credentials.json}" fcm_credentials.json
stage_file BACKUP_CA_CERT_FILE "${BACKUP_CA_CERT_FILE:-/recovery/certs/vidi_ca.crt}" vidi_ca.crt
stage_file BACKUP_CA_KEY_FILE "${BACKUP_CA_KEY_FILE:-/recovery/certs/vidi_ca.key}" vidi_ca.key
stage_file BACKUP_RELAY_CA_CERT_FILE "${BACKUP_RELAY_CA_CERT_FILE:-}" relay_ca.pem
stage_file BACKUP_RELAY_CA_KEY_FILE "${BACKUP_RELAY_CA_KEY_FILE:-}" relay_ca_key.pem
stage_file BACKUP_RELAY_KEYRING_FILE "${BACKUP_RELAY_KEYRING_FILE:-}" relay_keys.json
stage_file BACKUP_SIGNING_KEY_FILE "${BACKUP_SIGNING_KEY_FILE:-/secrets/backup-signing.key}" backup-signing.key
stage_file BACKUP_SIGNING_PUBLIC_KEY_FILE "${BACKUP_SIGNING_PUBLIC_KEY_FILE:-/secrets/backup-signing.pub}" backup-signing.pub

chown "$run_uid:$run_gid" "$secret_stage_dir"

exec setpriv --reuid="$run_uid" --regid="$run_gid" --clear-groups "$0" "$@"
