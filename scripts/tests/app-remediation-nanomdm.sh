#!/usr/bin/env bash
# Verify Secure Lock, profile/remediation and Relay adapters against Vidi's exact pinned NanoMDM source.
set -euo pipefail
: "${VIDI_TEST_POSTGRES_URL:?An isolated test PostgreSQL DSN is required}"
export VIDI_RELAY_NANOMDM_TEST_DSN="${VIDI_RELAY_NANOMDM_TEST_DSN:-$VIDI_TEST_POSTGRES_URL}"
remediation_repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
remediation_source=$(mktemp -d)
trap 'rm -rf -- "$remediation_source"' EXIT
remediation_commit=54b9eaf13b03e5f5b64965469964717347660fa5
git -C "$remediation_source" init -q
git -C "$remediation_source" remote add origin https://github.com/micromdm/nanomdm.git
git -C "$remediation_source" fetch -q --depth 1 origin "$remediation_commit"
git -C "$remediation_source" checkout -q --detach FETCH_HEAD
test "$(git -C "$remediation_source" rev-parse HEAD)" = "$remediation_commit"
git -C "$remediation_source" apply "$remediation_repo/services/mdm/pool.patch" "$remediation_repo/services/mdm/relay.patch"
git -C "$remediation_source" apply "$remediation_repo/services/mdm/app-remediation.patch" "$remediation_repo/services/mdm/secure-lock.patch"
cp "$remediation_repo"/services/mdm/vidi_pool*.go "$remediation_repo"/services/mdm/vidi_relay.go "$remediation_repo"/services/mdm/vidi_relay_test.go "$remediation_repo"/services/mdm/vidi_app_remediation*.go "$remediation_repo"/services/mdm/vidi_profile_repair*.go "$remediation_source/storage/pgsql/"
cp "$remediation_repo"/services/mdm/vidi_relay_identity*.go "$remediation_repo"/services/mdm/vidi_secure_lock*.go "$remediation_source/http/mdm/"
cp "$remediation_repo/services/mdm/vidi_relay_dump_test.go" "$remediation_source/service/dump/"
cp "$remediation_repo/services/mdm/vidi_lock_storage_test.go" "$remediation_source/storage/pgsql/"
cp "$remediation_repo/services/mdm/relay-storage.sql" "$remediation_source/storage/pgsql/vidi_relay_storage.sql"
cp "$remediation_repo/services/mdm/secure-lock-storage.sql" "$remediation_source/storage/pgsql/vidi_secure_lock_storage.sql"
cp -R "$remediation_repo/services/core/relaysecure" "$remediation_source/storage/pgsql/relaysecure"
for module in CRYPTO NET SYS TERM TEXT; do
    version=$(sed -n "s/^ARG X_${module}_VERSION=//p" "$remediation_repo/services/mdm/Dockerfile")
    test -n "$version"
    go -C "$remediation_source" get "golang.org/x/${module,,}@${version}"
done
go -C "$remediation_source" test -race ./storage/pgsql ./storage/pgsql/relaysecure ./http/mdm ./service/dump -count=1
