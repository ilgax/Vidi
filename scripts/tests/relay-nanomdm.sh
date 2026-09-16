#!/usr/bin/env bash
# Pinned upstream adapter integration; creates isolated schemas in the test DB.
set -euo pipefail
: "${VIDI_RELAY_NANOMDM_TEST_DSN:?An isolated test PostgreSQL DSN is required}"
relay_repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
relay_source=$(mktemp -d)
trap 'rm -rf -- "$relay_source"' EXIT
relay_commit=54b9eaf13b03e5f5b64965469964717347660fa5
git -C "$relay_source" init -q
git -C "$relay_source" remote add origin https://github.com/micromdm/nanomdm.git
git -C "$relay_source" fetch -q --depth 1 origin "$relay_commit"
git -C "$relay_source" checkout -q --detach FETCH_HEAD
test "$(git -C "$relay_source" rev-parse HEAD)" = "$relay_commit"
git -C "$relay_source" apply "$relay_repo/services/mdm/pool.patch" "$relay_repo/services/mdm/relay.patch"
cp "$relay_repo"/services/mdm/vidi_pool*.go "$relay_repo"/services/mdm/vidi_relay.go "$relay_repo"/services/mdm/vidi_relay_test.go "$relay_source/storage/pgsql/"
cp "$relay_repo/services/mdm/vidi_relay_dump_test.go" "$relay_source/service/dump/"
cp "$relay_repo"/services/mdm/vidi_relay_identity*.go "$relay_source/http/mdm/"
cp -R "$relay_repo/services/core/relaysecure" "$relay_source/storage/pgsql/relaysecure"
cp "$relay_repo/services/mdm/relay-storage.sql" "$relay_source/storage/pgsql/vidi_relay_storage.sql"
# Use the same reviewed dependency overrides as the production NanoMDM image.
for module in CRYPTO NET SYS TERM TEXT; do
    version=$(sed -n "s/^ARG X_${module}_VERSION=//p" "$relay_repo/services/mdm/Dockerfile")
    test -n "$version"
    go -C "$relay_source" get "golang.org/x/${module,,}@${version}"
done
go -C "$relay_source" test -race ./storage/pgsql ./storage/pgsql/relaysecure ./service/dump ./http/mdm
