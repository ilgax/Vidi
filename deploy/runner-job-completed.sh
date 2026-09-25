#!/usr/bin/env bash
set -Eeuo pipefail
if ! python3 /usr/local/lib/vidi/runner-maintenance-v2.py complete; then
  echo 'Runner post-job hygiene skipped after safety check' >&2
fi
