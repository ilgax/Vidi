#!/usr/bin/env bash
# Exercise the real Linux flock; no production paths or daemon are used.
set -euo pipefail
source_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work_dir=$(mktemp -d)
trap 'rm -rf "$work_dir"' EXIT
cd "$work_dir"
export VIDI_TEST_LOCK_HELPER="$source_root/deploy/operations-lock.sh"
# shellcheck disable=SC1090
source "$VIDI_TEST_LOCK_HELPER"
bash -c 'source "$VIDI_TEST_LOCK_HELPER"; echo "PASS: inherited lock does not deadlock"'
if env -u VIDI_OPERATIONS_LOCK_FD bash -c 'source "$VIDI_TEST_LOCK_HELPER"' 2>/dev/null; then
  echo 'Concurrent operation incorrectly acquired the lock' >&2
  exit 1
else
  [[ $? == 75 ]]
  echo 'PASS: independent operation is rejected while lock is held'
fi
exec 8>wrong-inode
if VIDI_OPERATIONS_LOCK_FD=8 bash -c 'source "$VIDI_TEST_LOCK_HELPER"' 2>/dev/null; then
  echo 'Forged inherited descriptor accepted' >&2
  exit 1
else
  [[ $? == 64 ]]
  echo 'PASS: inherited descriptor must match the shared lock inode'
fi
