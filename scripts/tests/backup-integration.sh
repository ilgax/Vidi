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
    local host=$1 port=$2 user=$3 password=$4 database=$5 query=$6
    local _
    for _ in $(seq 1 60); do
        if PGPASSWORD=$password psql \
            --host "$host" --port "$port" \
            --username "$user" --dbname "$database" \
            --tuples-only --no-align --command "$query" >/dev/null 2>&1; then
            return 0
        fi
        sleep 1
    done
    printf 'database did not become ready: %s/%s\n' "$host" "$database" >&2
    exit 1
}

wait_for_sql "$POSTGRES_HOST" 5432 "$POSTGRES_USER" "$POSTGRES_PASSWORD" "$POSTGRES_DB" \
    'SELECT version_num FROM alembic_version LIMIT 1'
wait_for_sql "$POSTGRES_HOST" 5432 "$POSTGRES_USER" "$POSTGRES_PASSWORD" "$NANOMDM_POSTGRES_DB" \
    'SELECT version FROM nanomdm_schema_meta LIMIT 1'

key_dir=$(mktemp -d)
identity=$key_dir/identity
wrong_identity=$key_dir/wrong-identity
signing_key=$key_dir/signing.key
signing_public=$key_dir/signing.pub
wrong_signing_key=$key_dir/wrong-signing.key
wrong_signing_public=$key_dir/wrong-signing.pub
restored_server_running=0

cleanup_integration() {
    if [ "$restored_server_running" -eq 1 ]; then
        pg_ctl --pgdata /tmp/restore-latest/postgres-data --mode fast stop >/dev/null 2>&1 || true
    fi
    rm -rf -- "$key_dir"
}
trap cleanup_integration EXIT

age-keygen --output "$identity" >/dev/null
age-keygen --output "$wrong_identity" >/dev/null
minisign -G -W -s "$signing_key" -p "$signing_public" >/dev/null 2>&1
minisign -G -W -s "$wrong_signing_key" -p "$wrong_signing_public" >/dev/null 2>&1
export BACKUP_AGE_RECIPIENT
BACKUP_AGE_RECIPIENT=$(age-keygen -y "$identity")
export BACKUP_AGE_IDENTITY_FILE=$identity
export BACKUP_SIGNING_KEY_FILE=$signing_key
export BACKUP_SIGNING_PUBLIC_KEY_FILE=$signing_public

if env -u BACKUP_AGE_RECIPIENT backupctl create >/tmp/missing-config.log 2>&1; then
    printf 'create accepted missing BACKUP_AGE_RECIPIENT\n' >&2
    exit 1
fi
if env -u BACKUP_SIGNING_KEY_FILE backupctl create >/tmp/missing-signing-key.log 2>&1; then
    printf 'create accepted missing BACKUP_SIGNING_KEY_FILE\n' >&2
    exit 1
fi

export BACKUP_NOW_UTC=2026-07-05T00:15:00Z
export BACKUP_SNAPSHOT_ID=integration-first
backupctl create
export BACKUP_NOW_UTC=2026-07-05T06:15:00Z
export BACKUP_SNAPSHOT_ID=integration-second
backupctl create --report-json >/tmp/created-snapshot.json
jq -e '.format == 1 and .release == "integration-test" and .physical_backup_checks == "passed" and .ciphertext_checks == "passed" and .signature_checks == "passed" and (.snapshot_key | contains("vidi-integration-second-sha256_"))' /tmp/created-snapshot.json >/dev/null

rolling_count=$(rclone lsf "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/2026/07" --files-only | wc -l)
monthly_count=$(rclone lsf "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/monthly/2026/07" --files-only | wc -l)
[ "$rolling_count" -eq 4 ]
[ "$monthly_count" -eq 2 ]

backupctl restore --snapshot latest --output-dir /tmp/restore-latest
pg_ctl --pgdata /tmp/restore-latest/postgres-data \
    --options "-p 55432 -k /tmp -h 127.0.0.1" \
    --log /tmp/restored-postgres.log start
restored_server_running=1
wait_for_sql 127.0.0.1 55432 "$POSTGRES_USER" "$POSTGRES_PASSWORD" "$POSTGRES_DB" 'SELECT 1'
export RESTORE_POSTGRES_HOST=127.0.0.1
export RESTORE_POSTGRES_PORT=55432
backupctl verify-restored --output-dir /tmp/restore-latest --report-json > /tmp/verification-report.json
jq -e '.database_checks == "passed" and .release == "integration-test" and (.snapshot_key | contains("vidi-integration-second-sha256_"))' /tmp/verification-report.json >/dev/null
backupctl inventory | jq -e '(.snapshots | length == 3) and all(.snapshots[]; .signature_present == true)' >/dev/null

PGPASSWORD=$POSTGRES_PASSWORD psql \
    --host "$RESTORE_POSTGRES_HOST" --port "$RESTORE_POSTGRES_PORT" \
    --username "$POSTGRES_USER" --dbname vidi \
    --tuples-only --no-align --command 'SELECT count(*) FROM users' | grep -qx 1
PGPASSWORD=$POSTGRES_PASSWORD psql \
    --host "$RESTORE_POSTGRES_HOST" --port "$RESTORE_POSTGRES_PORT" \
    --username "$POSTGRES_USER" --dbname nanomdm \
    --tuples-only --no-align --command 'SELECT count(*) FROM enrollment' | grep -qx 1

if backupctl restore --snapshot latest --output-dir /tmp/restore-latest >/tmp/nonempty.log 2>&1; then
    printf 'restore accepted non-empty target without override\n' >&2
    exit 1
fi
mkdir -p /tmp/forced-restore
printf 'occupied\n' > /tmp/forced-restore/existing
backupctl restore --snapshot latest --force-nonempty --output-dir /tmp/forced-restore

export BACKUP_SIGNING_PUBLIC_KEY_FILE=$wrong_signing_public
if backupctl restore --snapshot latest --output-dir /tmp/wrong-signature >/tmp/wrong-signature.log 2>&1; then
    printf 'restore accepted snapshot with the wrong signing public key\n' >&2
    exit 1
fi
export BACKUP_SIGNING_PUBLIC_KEY_FILE=$signing_public

export BACKUP_AGE_IDENTITY_FILE=$wrong_identity
if backupctl restore --snapshot latest --output-dir /tmp/wrong-age >/tmp/wrong-key.log 2>&1; then
    printf 'restore accepted wrong age identity\n' >&2
    exit 1
fi
export BACKUP_AGE_IDENTITY_FILE=$identity

latest_relative=$(rclone lsf \
    "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling" --recursive --files-only \
    | grep '\.tar\.age$' | sort | tail -n 1)
latest_leaf=${latest_relative##*/}
replay_base="vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/9999/12/${latest_leaf}"
rclone copyto \
    "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/${latest_relative}.minisig" \
    "${replay_base}.minisig"
rclone copyto \
    "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/${latest_relative}" \
    "$replay_base"
if backupctl restore --snapshot latest --output-dir /tmp/replayed-snapshot >/tmp/replay.log 2>&1; then
    printf 'restore accepted a signed snapshot replayed under a later object prefix\n' >&2
    exit 1
fi
rclone deletefile "${replay_base}.minisig"
rclone deletefile "$replay_base"

corrupt=/tmp/corrupt.tar.age
corrupt_signature=${corrupt}.minisig
printf 'corrupt' > "$corrupt"
minisign -S -s "$signing_key" -m "$corrupt" -x "$corrupt_signature" -t 'Vidi backup corrupt' >/dev/null
zeros=$(printf '%064d' 0)
corrupt_key="vidi-corrupt-sha256_${zeros}.tar.age"
rclone copyto "$corrupt_signature" \
    "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/9999/12/${corrupt_key}.minisig"
rclone copyto "$corrupt" \
    "vidir2:${R2_BUCKET_NAME}/${BACKUP_R2_PREFIX}/rolling/9999/12/${corrupt_key}"
if backupctl restore --snapshot corrupt --output-dir /tmp/corrupt-restore >/tmp/corrupt.log 2>&1; then
    printf 'restore accepted corrupt ciphertext\n' >&2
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
if backupctl create --report-json >/tmp/interrupted-report.json 2>/tmp/interrupted.log; then
    printf 'create accepted interrupted upload\n' >&2
    exit 1
fi
[ ! -e "$BACKUP_LAST_SUCCESS_FILE" ]
[ ! -s /tmp/interrupted-report.json ]
export R2_ENDPOINT=$old_endpoint
export RCLONE_TIMEOUT=$old_rclone_timeout
export RCLONE_CONTIMEOUT=$old_rclone_contimeout
export RCLONE_RETRIES=$old_rclone_retries
export RCLONE_LOW_LEVEL_RETRIES=$old_rclone_low_level_retries

printf 'backup integration checks complete\n'
