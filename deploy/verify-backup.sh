#!/usr/bin/env bash
set -Eeuo pipefail

compose_file=${BACKUP_VERIFY_COMPOSE_FILE:-/opt/vidi/deploy/backup-verifier.compose.yml}

cleanup() {
    docker compose -f "$compose_file" down --volumes --remove-orphans >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker compose -f "$compose_file" pull backup-materialize backup-verifier verifier-db
docker compose -f "$compose_file" run --rm --no-deps backup-materialize
docker compose -f "$compose_file" up --no-deps --detach --wait verifier-db
docker compose -f "$compose_file" run --rm --no-deps backup-verifier
