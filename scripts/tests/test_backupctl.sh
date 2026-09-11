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
printf 'backupctl unit checks complete\n'
