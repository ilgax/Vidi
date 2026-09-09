#!/usr/bin/env bash
set -Eeuo pipefail
umask 077
export LC_ALL=C

# Root-only singleton covers diagnostics/reporting as well as cleanup.
exec 9</var/lib/vidi-runner-maintenance/maintenance.lock
if ! flock --nonblock 9; then
  echo 'Runner maintenance already running; skipped'
  exit 0
fi

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
disk=${VIDI_RUNNER_DISK_PATH:-/}
[[ "$disk" =~ ^/[A-Za-z0-9/_.-]{0,127}$ ]] || { echo 'Invalid filesystem path' >&2; exit 64; }
cleanup_threshold=${VIDI_RUNNER_CLEANUP_THRESHOLD:-75}
warning_threshold=${VIDI_RUNNER_WARNING_THRESHOLD:-80}
critical_threshold=${VIDI_RUNNER_CRITICAL_THRESHOLD:-90}
resolve_threshold=${VIDI_RUNNER_RESOLVE_THRESHOLD:-75}
cache_age=${VIDI_RUNNER_CACHE_MAX_AGE:-168h}
for threshold in "$cleanup_threshold" "$warning_threshold" "$critical_threshold" "$resolve_threshold"; do
  [[ "$threshold" =~ ^(0|[1-9][0-9]?|100)$ ]] || { echo 'Invalid disk threshold' >&2; exit 64; }
done
if (( resolve_threshold > cleanup_threshold || cleanup_threshold > warning_threshold || warning_threshold >= critical_threshold )); then
  echo 'Invalid disk threshold ordering' >&2
  exit 64
fi
[[ "$cache_age" =~ ^[1-9][0-9]{0,4}h$ ]] || { echo 'Invalid cache age' >&2; exit 64; }

measure_disk() {
  local sample
  sample=$(df --block-size=1 --output=size,used,avail,pcent -- "$disk" 2>/dev/null) || return 1
  read -r total used free percent <<< "${sample##*$'\n'}"
  percent=${percent%\%}
  [[ "$total $used $free $percent" =~ ^[0-9]+\ [0-9]+\ -?[0-9]+\ [0-9]+$ ]] || return 1
  # Exhausted reserved blocks can make df's available count negative and usage
  # exceed 100%. Treat that as full, never as a reason to skip reclamation.
  (( free >= 0 )) || free=0
  (( percent <= 100 )) || percent=100
  (( total > 0 && used <= total && free <= total - used ))
}
measure_disk || { echo 'Filesystem measurement failed; no cleanup' >&2; exit 1; }
before=$free
level=none
attempted=false
succeeded=false
status=not_needed

prune() {
  local age_args=()
  [[ "$1" != aged ]] || age_args=(--filter "until=$cache_age")
  level=$1
  attempted=true
  # Do not use system prune: keep the command allowlist explicit. Docker decides
  # which objects are unused. No volumes, workspace or daemon files are touched.
  for resource in builder image container; do
    local flags=(-af)
    [[ "$resource" != container ]] || flags=(-f)
    if ! docker "$resource" prune "${flags[@]}" "${age_args[@]}" >/dev/null 2>&1; then
      succeeded=false
      status=failed
      echo "Docker $resource cleanup failed" >&2
    fi
  done
}

if (( percent >= cleanup_threshold )); then
  # Preserve host.lock as the job gate for upgrades from the original runtime.
  exec 8</var/lib/vidi-runner-maintenance/host.lock
  flock --exclusive 8
  measure_disk || { echo 'Filesystem remeasurement failed' >&2; exit 1; }
  before=$free
  if (( percent >= cleanup_threshold )); then
    guard=0
    python3 "$script_dir/runner-job-guard.py" || guard=$?
    case "$guard" in
      0)
        succeeded=true
        status=succeeded
        prune aged
        measure_disk || { echo 'Filesystem remeasurement failed' >&2; exit 1; }
        if (( percent >= critical_threshold )); then
          prune aggressive
        fi
        ;;
      1) status=job_active ;;
      *) status=guard_unavailable ;;
    esac
    measure_disk || { echo 'Filesystem remeasurement failed' >&2; exit 1; }
  fi
  flock --unlock 8
  exec 8<&-
fi

# Read-only measurement; a live/racing/unreadable workspace is reported as
# unavailable instead of a misleading zero. Do not transmit its path.
work_bytes=null
work_status=unavailable
if [[ -n "${VIDI_RUNNER_WORK_DIR:-}" && -d "$VIDI_RUNNER_WORK_DIR" ]]; then
  if work_sample=$(timeout --kill-after=5s 45s du -sx --block-size=1 -- "$VIDI_RUNNER_WORK_DIR" 2>/dev/null); then
    read -r candidate _ <<< "$work_sample"
    if [[ "$candidate" =~ ^[0-9]+$ ]]; then
      work_bytes=$candidate
      work_status=measured
    fi
  fi
fi

state=watch
if (( percent < resolve_threshold )); then state=healthy
elif (( percent >= critical_threshold )); then state=critical
elif (( percent >= warning_threshold )); then state=warning
fi
echo "Runner disk state=$state used_percent=$percent cleanup=$level cleanup_status=$status runner_work_bytes=$work_bytes"

# Reporting is optional and must never control local reclamation. No secrets in
# argv, logs, redirects, arbitrary command output or incident evidence.
export VIDI_REPORT_TOTAL=$total VIDI_REPORT_USED=$used VIDI_REPORT_FREE=$free VIDI_REPORT_PERCENT=$percent
export VIDI_REPORT_BEFORE=$before VIDI_REPORT_WORK=$work_bytes VIDI_REPORT_WORK_STATUS=$work_status
export VIDI_REPORT_LEVEL=$level VIDI_REPORT_ATTEMPTED=$attempted VIDI_REPORT_SUCCEEDED=$succeeded VIDI_REPORT_STATUS=$status
export VIDI_REPORT_FILESYSTEM=$disk
python3 - <<'PY'
import datetime
import json
import os
import re
import socket
import urllib.error
import urllib.parse
import urllib.request

env = os.environ
url, key = env.get('VIDI_RUNNER_HEALTH_URL', ''), env.get('VIDI_RUNNER_HEALTH_KEY', '')
if not url and not key:
    print('Runner health reporting is not configured')
    raise SystemExit(0)
try:
    parsed = urllib.parse.urlsplit(url)
except ValueError:
    print('Runner health reporting configuration invalid; local maintenance completed')
    raise SystemExit(0)
if (parsed.scheme != 'https' or not parsed.hostname or parsed.username or parsed.password
        or parsed.query or parsed.fragment or not re.fullmatch(r'[A-Za-z0-9_-]{32,256}', key)):
    print('Runner health reporting configuration invalid; local maintenance completed')
    raise SystemExit(0)

def value(name):
    return env['VIDI_REPORT_' + name]

data = dict(
    runner_name=env.get('VIDI_RUNNER_NAME', ''), hostname=socket.gethostname(),
    filesystem=value('FILESYSTEM'), total_bytes=int(value('TOTAL')),
    used_bytes=int(value('USED')), free_bytes=int(value('FREE')), used_percent=int(value('PERCENT')),
    runner_work_bytes=json.loads(value('WORK')), runner_work_status=value('WORK_STATUS'),
    cleanup_level=value('LEVEL'), cleanup_attempted=value('ATTEMPTED') == 'true',
    cleanup_succeeded=value('SUCCEEDED') == 'true', cleanup_status=value('STATUS'),
    free_bytes_before_cleanup=int(value('BEFORE')), free_bytes_after_cleanup=int(value('FREE')),
    observed_at=datetime.datetime.now(datetime.timezone.utc).isoformat(),
)

class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None

request = urllib.request.Request(url, data=json.dumps(data).encode(), method='POST',
    headers={'Authorization': 'Bearer ' + key, 'Content-Type': 'application/json'})
try:
    # Bypass environment proxies; do not forward the dedicated key elsewhere.
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect())
    with opener.open(request, timeout=15) as response:
        if response.status != 200:
            raise ValueError('unexpected response')
    print('Runner health observation accepted')
except (OSError, ValueError, urllib.error.URLError):
    print('Runner health reporting failed; local maintenance completed')
PY
