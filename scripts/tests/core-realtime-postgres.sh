#!/usr/bin/env bash
set -euo pipefail
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CONTAINER="vidi-b2-b3-postgres-${PPID}-$$"
cleanup() { docker rm -fv "$CONTAINER" >/dev/null 2>&1 || true; }
trap cleanup EXIT
docker run --rm -d --name "$CONTAINER" -e POSTGRES_USER=vidi_test -e POSTGRES_PASSWORD=vidi_test_password -e POSTGRES_DB=vidi_test -p 127.0.0.1::5432 postgres:16-alpine >/dev/null
port=""
for _ in $(seq 1 30); do
 if docker exec "$CONTAINER" pg_isready -U vidi_test -d vidi_test >/dev/null 2>&1; then
  port="$(docker port "$CONTAINER" 5432/tcp | awk -F: 'NR == 1 { print $NF }')"; break
 fi
 sleep 1
done
if [[ -z "$port" ]]; then echo 'Isolated PostgreSQL fixture unavailable' >&2; exit 1; fi
export VIDI_TEST_POSTGRES_URL="postgres://vidi_test:vidi_test_password@127.0.0.1:${port}/vidi_test?sslmode=disable"
cd "$ROOT_DIR/services/core"
go test -race -tags=integration ./internal/api -run '^Test(WSSubscriptionsPostgres|OwnershipGate|QueuedWebsocketPayload|OverviewScreenTimePostgres|MediaActivityPostgres)' -count=1
