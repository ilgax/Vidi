#!/usr/bin/env bash
set -Eeuo pipefail

compose_file=${BACKUP_VERIFY_COMPOSE_FILE:-/opt/vidi/deploy/backup-verifier.compose.yml}
script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=load-deployed-image-tag.sh
# shellcheck disable=SC1091
source "$script_dir/load-deployed-image-tag.sh"
load_deployed_image_tag

compose() {
    docker compose --env-file "$VIDI_DEPLOYMENT_ENV_FILE" -f "$compose_file" "$@"
}

cleanup() {
    compose down --volumes --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

compose pull backup-materialize backup-verifier verifier-db
compose run --rm --no-deps backup-materialize
compose up --no-deps --detach --wait verifier-db
compose run --rm --no-deps backup-verifier
