#!/usr/bin/env bash
set -Eeuo pipefail

mode=${1:-scheduled}
shift || true
repo_root=${VIDI_ROOT:-/opt/vidi}
cd "$repo_root"

if [[ ! -s .deploy/image-tag.env ]]; then
  echo "Missing immutable deployed image tag: $repo_root/.deploy/image-tag.env" >&2
  exit 66
fi
if [[ ! -s .deploy/active-release ]]; then
  echo "Missing active release marker: $repo_root/.deploy/active-release" >&2
  exit 66
fi

release=$(<.deploy/active-release)
case "$mode" in
  scheduled)
    command=(backup-dispatch scheduled)
    ;;
  requested)
    command=(backup-dispatch requested)
    ;;
  freshness)
    command=(backupctl freshness "${1:-25200}")
    ;;
  *)
    echo "usage: run-backup.sh scheduled|requested|freshness [MAX_AGE_SECONDS]" >&2
    exit 64
    ;;
esac

exec docker compose \
  --env-file .env \
  --env-file .deploy/image-tag.env \
  --profile backup \
  run --rm \
  -e "VIDI_RELEASE=$release" \
  backup "${command[@]}"
