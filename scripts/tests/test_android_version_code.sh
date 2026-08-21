#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
helper="$repo_root/deploy/production/android-version-code.sh"

test "$(bash "$helper" v1.2.3)" = "1203"
test "$(bash "$helper" v1.3.0)" = "1300"

if bash "$helper" v1.2.3-rc1 >/dev/null 2>&1; then
  echo "Prerelease tag was accepted" >&2
  exit 1
fi
if bash "$helper" 1.2.3 >/dev/null 2>&1; then
  echo "Unprefixed release was accepted" >&2
  exit 1
fi

echo "Android version-code contract passed."
