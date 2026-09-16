#!/usr/bin/env bash
# Verify the remediation adapter against Vidi's exact pinned NanoMDM source.
set -euo pipefail
: "${VIDI_TEST_POSTGRES_URL:?An isolated test PostgreSQL DSN is required}"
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
git -C "$remediation_source" apply "$remediation_repo/services/mdm/app-remediation.patch"
cp "$remediation_repo"/services/mdm/vidi_pool*.go "$remediation_repo"/services/mdm/vidi_relay.go "$remediation_repo"/services/mdm/vidi_app_remediation*.go "$remediation_repo"/services/mdm/vidi_profile_repair*.go "$remediation_source/storage/pgsql/"
cp "$remediation_repo"/services/mdm/vidi_relay_identity*.go "$remediation_source/http/mdm/"
cp -R "$remediation_repo/services/core/relaysecure" "$remediation_source/storage/pgsql/relaysecure"
for module in CRYPTO NET SYS TERM TEXT; do
    version=$(sed -n "s/^ARG X_${module}_VERSION=//p" "$remediation_repo/services/mdm/Dockerfile")
    test -n "$version"
    go -C "$remediation_source" get "golang.org/x/${module,,}@${version}"
done
go -C "$remediation_source" test -race ./storage/pgsql -run '^TestVidi(AppRemediation|ProfileRepair)' -count=1
