#!/usr/bin/env bash
set -Eeuo pipefail

mode=${1:-scheduled}
shift || true
repo_root=${VIDI_ROOT:-/opt/vidi}
backup_work_host=${BACKUP_WORK_HOST_DIR:-/var/lib/vidi-backup-work}
cd "$repo_root"

# shellcheck source=operations-lock.sh
# shellcheck disable=SC1091
source "$repo_root/deploy/operations-lock.sh"

if [[ ! -s .deploy/image-tag.env ]]; then
  echo "Missing immutable deployed image tag: $repo_root/.deploy/image-tag.env" >&2
  exit 66
fi
if [[ ! -s .deploy/active-release ]]; then
  echo "Missing active release marker: $repo_root/.deploy/active-release" >&2
  exit 66
fi
if [[ ! -d "$backup_work_host" ]]; then
  echo "Missing disk-backed backup work directory: $backup_work_host" >&2
  exit 66
fi

release=$(<.deploy/active-release)
unit_enabled() {
  local unit=$1
  if command -v systemctl >/dev/null 2>&1 && systemctl is-enabled --quiet "$unit" 2>/dev/null; then
    printf 'true'
  else
    printf 'false'
  fi
}

scheduler_enabled=$(unit_enabled vidi-backup.timer)
watchdog_enabled=$(unit_enabled vidi-backup-watchdog.timer)
request_worker_enabled=$(unit_enabled vidi-backup-request.timer)

case "$mode" in
  scheduled)
    command=(backup-dispatch scheduled)
    ;;
  requested)
    command=(backup-dispatch requested)
    ;;
  freshness)
    command=(backupctl freshness "${1:-64800}")
    ;;
  maintenance)
    # The admitted host-maintenance executor validates this fresh, signed
    # physical-backup receipt before stopping any application writers.
    command=(backupctl create --report-json)
    ;;
  *)
    echo "usage: run-backup.sh scheduled|requested|maintenance|freshness [MAX_AGE_SECONDS]" >&2
    exit 64
    ;;
esac

exec docker compose \
  --env-file .env \
  --env-file .deploy/image-tag.env \
  --profile backup \
  run --rm --no-deps -T \
  --user 0:0 \
  --cap-add CHOWN \
  --cap-add DAC_READ_SEARCH \
  --cap-add SETGID \
  --cap-add SETUID \
  --volume "$backup_work_host:/work" \
  -e "VIDI_RELEASE=$release" \
  -e "BACKUP_SCHEDULER_ENABLED=$scheduler_enabled" \
  -e "BACKUP_WATCHDOG_ENABLED=$watchdog_enabled" \
  -e "BACKUP_REQUEST_WORKER_ENABLED=$request_worker_enabled" \
  -e BACKUP_WORK_DIR=/work \
  -e TMPDIR=/work \
  -e HOME=/work \
  backup "${command[@]}"
