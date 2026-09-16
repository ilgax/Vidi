#!/usr/bin/env bash
set -Eeuo pipefail
# shellcheck disable=SC2317

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
export BACKUPCTL_LIB_ONLY=1
# shellcheck source=scripts/backupctl
source "$ROOT/scripts/backupctl"

if grep -q $'\r' "$ROOT/scripts/backupctl"; then
    printf 'FAIL: backupctl contains CRLF line endings\n' >&2
    exit 1
fi

fail() {
    printf 'FAIL: %s\n' "$*" >&2
    exit 1
}

assert_eq() {
    [ "$1" = "$2" ] || fail "expected '$2', got '$1'"
}

# Each upload starts a new rclone process. Object-only credentials must never
# require bucket creation, even when an inherited config enables that check.
test_existing_bucket_configuration() {
    local R2_BUCKET_NAME R2_ACCESS_KEY_ID R2_SECRET_ACCESS_KEY R2_ENDPOINT
    export R2_BUCKET_NAME=existing R2_ACCESS_KEY_ID=test R2_SECRET_ACCESS_KEY=test
    export R2_ENDPOINT=https://objects.invalid
    export RCLONE_CONFIG_VIDIR2_NO_CHECK_BUCKET=false
    configure_rclone
    assert_eq "$RCLONE_CONFIG_VIDIR2_NO_CHECK_BUCKET" true
    assert_eq "$(remote_root)" "vidir2:existing/${BACKUP_R2_PREFIX:-prod}"
}
test_existing_bucket_configuration

checksum=0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef
actual=$(expected_checksum_from_name "rolling/2026/07/vidi-id-sha256_${checksum}.tar.age")
assert_eq "$actual" "$checksum"

if expected_checksum_from_name "vidi-no-checksum.tar.age" >/dev/null 2>&1; then
    fail "accepted snapshot name without checksum"
fi

if (unset REQUIRED_TEST_VALUE; require_env REQUIRED_TEST_VALUE >/dev/null 2>&1); then
    fail "accepted missing environment variable"
fi

validate_identifier TEST_DB "valid_name_1"
if (validate_identifier TEST_DB "bad-name" >/dev/null 2>&1); then
    fail "accepted unsafe PostgreSQL identifier"
fi
assert_eq "$(sql_ident 'role_name')" '"role_name"'
assert_eq "$(sql_literal "pa'ss")" "'pa''ss'"

rclone() {
    if [ "$1" = lsf ]; then
        printf '%s\n' \
            '2026/06/vidi-old-sha256_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.tar.age' \
            '2026/07/vidi-new-sha256_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.tar.age' \
            '2026/99/vidi-signature-only-sha256_cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc.tar.age.minisig'
        return 0
    fi
    return 1
}
latest=$(resolve_snapshot_key latest 'remote:bucket/prod')
assert_eq "$latest" 'rolling/2026/07/vidi-new-sha256_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.tar.age'

rclone() {
    if [ "$1" = lsf ]; then
        printf '%s\n' \
            'rolling/2026/07/vidi-school-sha256_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.tar.age' \
            'rolling/2026/07/vidi-school-extra-sha256_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.tar.age'
        return 0
    fi
    return 1
}
exact=$(resolve_snapshot_key school 'remote:bucket/prod')
assert_eq "$exact" 'rolling/2026/07/vidi-school-sha256_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.tar.age'

if resolve_snapshot_key school-ex 'remote:bucket/prod' >/dev/null 2>&1; then
    fail "snapshot lookup accepted a substring identifier"
fi

rclone() {
    if [ "$1" = lsf ]; then
        printf '%s\n' snapshot.tar.age
        return 0
    fi
    fail "duplicate upload attempted a write"
}
if (upload_unique local remote:bucket/path/snapshot.tar.age >/dev/null 2>&1); then
    fail "accepted duplicate remote snapshot"
fi

restore_dir=$(mktemp -d)
printf 'occupied\n' > "$restore_dir/existing"
if (prepare_restore_output "$restore_dir" 0 >/dev/null 2>&1); then
    fail "accepted non-empty physical restore target without override"
fi
prepare_restore_output "$restore_dir" 1 >/dev/null
[ -z "$(find "$restore_dir" -mindepth 1 -print -quit)" ] || fail "forced restore target was not emptied"
if (prepare_restore_output / 1 >/dev/null 2>&1); then
    fail "accepted filesystem root as restore target"
fi

if grep -Eq 'pg_dump(all)?|pg_restore' "$ROOT/scripts/backupctl"; then
    fail "physical backup CLI still contains logical dump commands"
fi
grep -q 'pg_basebackup' "$ROOT/scripts/backupctl" || fail "physical base backup command missing"
grep -q 'pg_verifybackup' "$ROOT/scripts/backupctl" || fail "physical backup verification missing"
grep -q 'minisign -S' "$ROOT/scripts/backupctl" || fail "detached signature creation missing"
signature_line=$(grep -n "verify_signature \"\$encrypted\" \"\$signature\"" "$ROOT/scripts/backupctl" | tail -n 1 | cut -d: -f1)
decrypt_line=$(grep -n 'age --decrypt' "$ROOT/scripts/backupctl" | cut -d: -f1)
[ "$signature_line" -lt "$decrypt_line" ] || fail "snapshot signature is not verified before decryption"

if grep -Eq 'rclone[[:space:]]+delete|rclone[[:space:]]+purge' "$ROOT/scripts/backupctl"; then
    fail "runtime backup CLI contains client-side deletion"
fi

for script in \
    "$ROOT/scripts/backup-dispatch" \
    "$ROOT/deploy/run-backup.sh" \
    "$ROOT/deploy/install-backup-runtime.sh"; do
    bash -n "$script" || fail "shell syntax invalid: $script"
done

grep -Fq 'backup-dispatch scheduled' "$ROOT/deploy/run-backup.sh" || fail "scheduled backups do not use audited dispatcher"
grep -Fq 'backup-dispatch requested' "$ROOT/deploy/run-backup.sh" || fail "manual backups do not use audited dispatcher"
grep -Fq "VIDI_RELEASE=\$release" "$ROOT/deploy/run-backup.sh" || fail "backup release is not derived from active deployment"
grep -Fq "'backup_runtime'" "$ROOT/scripts/backup-dispatch" || fail "backup worker heartbeat is not persisted"
grep -Fq 'backup.requested' "$ROOT/scripts/backup-dispatch" || fail "manual backup queue is not consumed"
grep -Fq 'backup.succeeded' "$ROOT/scripts/backup-dispatch" || fail "successful backup event is not recorded"
grep -Fq 'backup.failed' "$ROOT/scripts/backup-dispatch" || fail "failed backup event is not recorded"
grep -Fq 'flock -E 75' "$ROOT/deploy/systemd/vidi-backup-request.service" || fail "manual worker cannot distinguish lock contention from backup failure"
grep -Fq 'OnUnitActiveSec=1min' "$ROOT/deploy/systemd/vidi-backup-request.timer" || fail "manual request worker is not polled every minute"

marker=$(mktemp)
trap 'rm -f -- "$marker"; rm -rf -- "$restore_dir"' EXIT
export BACKUP_PING_URL=https://monitor.invalid
LAST_SUCCESS_FILE=$marker
printf '%s\n' "$(($(date -u +%s) + 60))" > "$marker"
if check_freshness 25200 >/dev/null 2>&1; then
    fail "accepted future-dated backup success marker"
fi

export R2_BUCKET_NAME=inventory-test R2_ACCESS_KEY_ID=test R2_SECRET_ACCESS_KEY=test R2_ENDPOINT=https://objects.invalid
export BACKUP_R2_PREFIX=inventory-prefix
rclone() {
    [[ $1 == lsjson && $2 == vidir2:inventory-test/inventory-prefix ]] || return 1
    jq -nc --arg hash "$checksum" '[
      {Path:("rolling/2026/09/vidi-snapshot-sha256_"+$hash+".tar.age"),Size:1234},
      {Path:("rolling/2026/09/vidi-snapshot-sha256_"+$hash+".tar.age.minisig"),Size:128},
      {Path:"private-unrelated-file",Size:12}]'
}
snapshot_inventory | jq -e '.snapshots | length == 1' >/dev/null || fail 'inventory included unrelated objects'
snapshot_inventory | jq -e '.snapshots[0] | .signature_present == true and .bytes == 1234' >/dev/null || fail 'inventory signature metadata incorrect'
snapshot_inventory | jq -e '.latest_upload.completed_at == 0' >/dev/null || fail 'inventory accepted a future upload timestamp'
printf 'rolling/2026/09/vidi-snapshot-sha256_%s.tar.age' "$checksum" > "$restore_dir/snapshot-key"
printf '{"created_at":"2026-09-11T00:00:00Z","release":"v1.4.2","schema":{"alembic":"revision","nanomdm":"1"},"password":"private-test"}' > "$restore_dir/manifest.json"
verification_report "$restore_dir" | jq -e '.database_checks == "passed" and (has("password") | not)' >/dev/null || fail 'verification report includes private data'
printf 'invalid-key' > "$restore_dir/snapshot-key"
if verification_report "$restore_dir" >/dev/null 2>&1; then fail 'verification report accepted invalid snapshot identity'; fi

# Observe the actual partial schema state without interpreting missing metadata
# as a completed migration. Failed queries must never look like an absent DB.
# shellcheck disable=SC2317,SC2329 # Called through initial_schema_state's query argument.
fixture_schema_query() {
    local sql=${!#}
    case "$sql" in
        *pg_database*) printf '%s\n' "$fixture_database" ;;
        *pg_class*) printf '%s\n' "$fixture_relation" ;;
        *json_agg*) printf '%s\n' "$fixture_versions" ;;
        *) return 1 ;;
    esac
}
fixture_database=0 fixture_relation=absent fixture_versions='[]'
assert_eq "$(initial_schema_state fixture_schema_query fixture alembic)" '{"state":"database_absent"}'
fixture_database=1
assert_eq "$(initial_schema_state fixture_schema_query fixture alembic)" '{"state":"relation_absent"}'
fixture_relation=r
assert_eq "$(initial_schema_state fixture_schema_query fixture nanomdm)" '{"state":"version_empty"}'
fixture_versions='["partial_head"]'
assert_eq "$(initial_schema_state fixture_schema_query fixture alembic)" '{"state":"versions","versions":["partial_head"]}'
fixture_versions='["invalid metadata"]'
if initial_schema_state fixture_schema_query fixture alembic >/dev/null 2>&1; then fail 'accepted unbounded schema version'; fi
fixture_relation=v
if initial_schema_state fixture_schema_query fixture alembic >/dev/null 2>&1; then fail 'accepted schema view'; fi
fixture_schema_query() { return 2; }
if initial_schema_state fixture_schema_query fixture alembic >/dev/null 2>&1; then fail 'failed schema query looked absent'; fi

initial_manifest="$restore_dir/initial.json"
jq -n --arg bundle "$checksum" '{schema:{alembic:"initial-provisioning",nanomdm:"initial-provisioning"},initial_deployment:{bundle:$bundle,schema:{alembic:{state:"version_empty"},nanomdm:{state:"database_absent"}}}}' > "$initial_manifest"
validate_initial_manifest "$initial_manifest"
for change in \
    '.initial_deployment.bundle="invalid"' \
    '.initial_deployment.schema.alembic={state:"versions",versions:[]}' \
    '.initial_deployment.schema.alembic={state:"versions",versions:[range(9)|tostring]}' \
    '.initial_deployment.schema.nanomdm.extra=true' \
    '.schema.alembic="completed"'; do
    jq "$change" "$initial_manifest" > "$restore_dir/invalid-initial.json"
    if validate_initial_manifest "$restore_dir/invalid-initial.json" >/dev/null 2>&1; then fail 'accepted invalid initial manifest'; fi
done

# The physical-backup boundary must reject changed source metadata or failed
# backup before copying recovery secrets, uploading or reporting success.
export POSTGRES_USER=fixture POSTGRES_DB=fixture NANOMDM_POSTGRES_DB=mdm POSTGRES_PASSWORD=fixture
(
    require_command() { :; }
    require_env() { :; }
    configure_rclone() { :; }
    ping_monitor() { :; }
    export BACKUP_PING_URL=https://monitor.invalid BACKUP_INITIAL_DEPLOYMENT_BUNDLE=$checksum
    STATE_DIR=$restore_dir
    physical_ran=$restore_dir/physical-ran
    copied=$restore_dir/copied
    trap 'cleanup' EXIT
    initial_schema_snapshot() {
        if [ -e "$physical_ran" ]; then printf '{"state":"after"}'; else printf '{"state":"before"}'; fi
    }
    create_physical_backup() { touch "$physical_ran"; }
    copy_recovery_files() { touch "$copied"; return 1; }
    if create_snapshot >/dev/null 2>&1; then fail 'accepted source metadata change'; fi
    if [ ! -f "$physical_ran" ] || [ -e "$copied" ]; then fail 'schema drift reached secret copying'; fi
    cleanup
    create_physical_backup() { return 1; }
    initial_schema_snapshot() { printf '{"state":"unchanged"}'; }
    if create_snapshot >/dev/null 2>&1; then fail 'accepted failed physical backup'; fi
    [ ! -e "$copied" ] || fail 'failed physical backup reached secret copying'
)

# Conditional callers disable Bash errexit inside functions. Every physical
# backup stage must still stop explicitly before a later command can hide failure.
(
    basebackup_ran=$restore_dir/basebackup-ran
    verified=$restore_dir/physical-verified
    psql_source() {
        local sql=${!#}
        if [[ "$sql" == *pg_tablespace* ]]; then
            [ "$physical_failure" != tablespace-query ] || return 19
            if [ "$physical_failure" = tablespaces ]; then printf '1\n'; else printf '0\n'; fi
        else
            [ "$physical_failure" != major-query ] || return 19
            if [ "$physical_failure" = major ]; then printf '17\n'; else printf '16\n'; fi
        fi
    }
    pg_basebackup() { touch "$basebackup_ran"; return 23; }
    verify_physical_backup() { touch "$verified"; }
    for physical_failure in tablespace-query tablespaces major-query major basebackup; do
        if create_physical_backup "$restore_dir/physical" "$restore_dir/physical-check" >/dev/null 2>&1; then
            fail "physical backup accepted $physical_failure failure"
        fi
        [ ! -e "$verified" ] || fail "$physical_failure reached verification"
        if [ "$physical_failure" != basebackup ]; then
            [ ! -e "$basebackup_ran" ] || fail "$physical_failure reached basebackup"
        fi
    done
    [ -e "$basebackup_ran" ] || fail 'basebackup failure was not exercised'
)
(
    archive_dir=$restore_dir/extract-source
    verified=$restore_dir/extract-verified
    mkdir -p "$archive_dir"
    pg_verifybackup() { touch "$verified"; }
    tar() {
        if [[ "$failure" == base && "$*" == *base.tar.gz* ]]; then return 31; fi
        if [[ "$failure" == wal && "$*" == *pg_wal.tar.gz* ]]; then return 32; fi
    }
    for failure in missing-base missing-wal missing-manifest base wal; do
        for name in base.tar.gz pg_wal.tar.gz backup_manifest; do printf 'fixture\n' > "$archive_dir/$name"; done
        case "$failure" in
            missing-base) rm "$archive_dir/base.tar.gz" ;;
            missing-wal) rm "$archive_dir/pg_wal.tar.gz" ;;
            missing-manifest) rm "$archive_dir/backup_manifest" ;;
        esac
        if verify_physical_backup "$archive_dir" "$restore_dir/extract-check-$failure" >/dev/null 2>&1; then
            fail "physical verification accepted $failure failure"
        fi
        [ ! -e "$verified" ] || fail "$failure reached physical verification"
    done
)
(
    export VIDI_RELEASE=v1.4.2
    jq() { return 41; }
    if write_manifest "$restore_dir" 2026-09-13T00:00:00Z fixture revision 1 >/dev/null 2>&1; then
        fail 'ordinary manifest accepted failed JSON serialization'
    fi
    if write_manifest "$restore_dir" 2026-09-13T00:00:00Z fixture initial-provisioning initial-provisioning "$checksum" '{}' >/dev/null 2>&1; then
        fail 'initial manifest accepted failed JSON serialization'
    fi
)
printf 'backupctl unit checks complete\n'

# Dedicated Relay recovery secrets join only the existing encrypted backup path.
relay_fixture_dir=$(mktemp -d)
(
    trap 'rm -rf -- "$relay_fixture_dir"' EXIT
    mkdir "$relay_fixture_dir/out"
    unset BACKUP_RELAY_CA_CERT_FILE BACKUP_RELAY_CA_KEY_FILE BACKUP_RELAY_KEYRING_FILE
    collect_relay_recovery "$relay_fixture_dir/out"
    printf 'fixture-ca' > "$relay_fixture_dir/ca"
    printf 'fixture-private-key' > "$relay_fixture_dir/key"
    printf 'fixture-keyring' > "$relay_fixture_dir/keys"
    export BACKUP_RELAY_CA_CERT_FILE="$relay_fixture_dir/ca"
    export BACKUP_RELAY_CA_KEY_FILE="$relay_fixture_dir/key"
    export BACKUP_RELAY_KEYRING_FILE="$relay_fixture_dir/keys"
    collect_relay_recovery "$relay_fixture_dir/out"
    assert_eq "$(stat -c '%a' "$relay_fixture_dir/out/relay_keys.json")" 600
    cmp "$relay_fixture_dir/key" "$relay_fixture_dir/out/relay_ca_key.pem" || fail 'Relay recovery changed material'
    if (BACKUP_RELAY_KEYRING_FILE=missing collect_relay_recovery "$relay_fixture_dir/out" >/dev/null 2>&1); then fail 'partial Relay recovery accepted'; fi
)
