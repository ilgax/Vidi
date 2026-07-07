#!/usr/bin/env bash
set -Eeuo pipefail
# shellcheck disable=SC2317

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
export BACKUPCTL_LIB_ONLY=1
# shellcheck source=scripts/backupctl
source "$ROOT/scripts/backupctl"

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
            '2026/07/vidi-new-sha256_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.tar.age'
        return 0
    fi
    return 1
}
latest=$(resolve_snapshot_key latest 'remote:bucket/prod')
assert_eq "$latest" 'rolling/2026/07/vidi-new-sha256_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb.tar.age'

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

database_exists() { return 0; }
database_has_user_tables() { return 0; }
target_psql() { fail "target_psql should not run for refused non-empty target"; }
if (prepare_target_database occupied owner 0 >/dev/null 2>&1); then
    fail "accepted non-empty restore target without override"
fi

if grep -Eq 'rclone[[:space:]]+delete|rclone[[:space:]]+purge' "$ROOT/scripts/backupctl"; then
    fail "runtime backup CLI contains client-side deletion"
fi

printf 'backupctl unit checks complete\n'
