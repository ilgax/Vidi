#!/usr/bin/env bash
set -Eeuo pipefail

export RCLONE_CONFIG_VIDIR2_TYPE=s3
export RCLONE_CONFIG_VIDIR2_PROVIDER=Minio
export RCLONE_CONFIG_VIDIR2_ACCESS_KEY_ID=$R2_ACCESS_KEY_ID
export RCLONE_CONFIG_VIDIR2_SECRET_ACCESS_KEY=$R2_SECRET_ACCESS_KEY
export RCLONE_CONFIG_VIDIR2_ENDPOINT=$R2_ENDPOINT
export RCLONE_CONFIG_VIDIR2_FORCE_PATH_STYLE=true
rclone mkdir "vidir2:${R2_BUCKET_NAME}"

wait_for_sql() {
    local host=$1 user=$2 password=$3 database=$4 query=$5
    local _
    for _ in $(seq 1 60); do
        if PGPASSWORD=$password psql \
            --host "$host" \
            --username "$user" \
            --dbname "$database" \
            --tuples-only --no-align \
            --command "$query" >/dev/null 2>&1; then
            return 0
        fi
        sleep 1
    done
    printf 'database did not become ready: %s/%s\n' "$host" "$database" >&2
    exit 1
}

wait_for_sql "$POSTGRES_HOST" "$POSTGRES_USER" "$POSTGRES_PASSWORD" "$POSTGRES_DB" \
    'SELECT version_num FROM alembic_version LIMIT 1'
wait_for_sql "$POSTGRES_HOST" "$POSTGRES_USER" "$POSTGRES_PASSWORD" "$NANOMDM_POSTGRES_DB" \
    'SELECT version FROM nanomdm_schema_meta LIMIT 1'
wait_for_sql "$RESTORE_POSTGRES_HOST" "$RESTORE_POSTGRES_USER" "$RESTORE_POSTGRES_PASSWORD" postgres \
    'SELECT 1'

key_dir=$(mktemp -d)
identity=$key_dir/identity
wrong_identity=$key_dir/wrong-identity
trap 'rm -rf -- "$key_dir"' EXIT
age-keygen --output "$identity" >/dev/null
age-keygen --output "$wrong_identity" >/dev/null
export BACKUP_AGE_RECIPIENT
BACKUP_AGE_RECIPIENT=$(age-keygen -y "$identity")
export BACKUP_AGE_IDENTITY_FILE=$identity

if env -u BACKUP_AGE_RECIPIENT backupctl create >/tmp/missing-config.log 2>&1; then
    printf 'create accepted missing BACKUP_AGE_RECIPIENT\n' >&2
    exit 1
fi

export BACKUP_NOW_UTC=2026-07-05T00:15:00Z
export BACKUP_SNAPSHOT_ID=integration-first
backupctl create
export BACKUP_NOW_UTC=2026-07-05T06:15:00Z
export BACKUP_SNAPSHOT_ID=integration-second
backupctl create

rolling_count=$(rclone lsf "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/2026/07" --files-only | wc -l)
monthly_count=$(rclone lsf "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/monthly/2026/07" --files-only | wc -l)
[ "$rolling_count" -eq 2 ]
[ "$monthly_count" -eq 1 ]

backupctl verify --snapshot latest

PGPASSWORD=$RESTORE_POSTGRES_PASSWORD psql \
    --host "$RESTORE_POSTGRES_HOST" --username "$RESTORE_POSTGRES_USER" --dbname vidi \
    --tuples-only --no-align --command 'SELECT count(*) FROM users' | grep -qx 1
PGPASSWORD=$RESTORE_POSTGRES_PASSWORD psql \
    --host "$RESTORE_POSTGRES_HOST" --username "$RESTORE_POSTGRES_USER" --dbname nanomdm \
    --tuples-only --no-align --command 'SELECT count(*) FROM enrollment' | grep -qx 1

if backupctl restore --snapshot latest --output-dir /tmp/second-restore >/tmp/nonempty.log 2>&1; then
    printf 'restore accepted non-empty target without override\n' >&2
    exit 1
fi
backupctl restore --snapshot latest --force-nonempty --output-dir /tmp/forced-restore

export BACKUP_AGE_IDENTITY_FILE=$wrong_identity
if backupctl verify --snapshot latest >/tmp/wrong-key.log 2>&1; then
    printf 'verify accepted wrong age identity\n' >&2
    exit 1
fi
export BACKUP_AGE_IDENTITY_FILE=$identity

corrupt=/tmp/corrupt.tar.age
printf 'corrupt' > "$corrupt"
zeros=$(printf '%064d' 0)
rclone copyto "$corrupt" \
    "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/9999/12/vidi-corrupt-sha256_${zeros}.tar.age"
if backupctl verify --snapshot corrupt >/tmp/corrupt.log 2>&1; then
    printf 'verify accepted corrupt ciphertext\n' >&2
    exit 1
fi

old_endpoint=$R2_ENDPOINT
old_rclone_timeout=${RCLONE_TIMEOUT:-}
old_rclone_contimeout=${RCLONE_CONTIMEOUT:-}
old_rclone_retries=${RCLONE_RETRIES:-}
old_rclone_low_level_retries=${RCLONE_LOW_LEVEL_RETRIES:-}
export R2_ENDPOINT=http://127.0.0.1:1
export RCLONE_TIMEOUT=2s
export RCLONE_CONTIMEOUT=1s
export RCLONE_RETRIES=1
export RCLONE_LOW_LEVEL_RETRIES=1
export BACKUP_STATE_DIR=/tmp/interrupted-state
export BACKUP_LAST_SUCCESS_FILE=/tmp/interrupted-state/last-success
export BACKUP_NOW_UTC=2026-07-05T12:15:00Z
export BACKUP_SNAPSHOT_ID=integration-interrupted
if backupctl create >/tmp/interrupted.log 2>&1; then
    printf 'create accepted interrupted upload\n' >&2
    exit 1
fi
[ ! -e "$BACKUP_LAST_SUCCESS_FILE" ]
export R2_ENDPOINT=$old_endpoint
export RCLONE_TIMEOUT=$old_rclone_timeout
export RCLONE_CONTIMEOUT=$old_rclone_contimeout
export RCLONE_RETRIES=$old_rclone_retries
export RCLONE_LOW_LEVEL_RETRIES=$old_rclone_low_level_retries

printf 'backup integration checks complete\n'
