#!/usr/bin/env bash
set -Eeuo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
if [[ ${1:-} == --doctor && $# -eq 1 ]]; then
  exec python3 "$script_dir/runner-maintenance-v2.py" doctor
fi
[[ $# -eq 0 ]] || { echo 'Usage: runner-maintenance.sh [--doctor]' >&2; exit 64; }
exec python3 "$script_dir/runner-maintenance-v2.py" timer
