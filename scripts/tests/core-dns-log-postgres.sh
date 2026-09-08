#!/usr/bin/env bash
set -euo pipefail

# Run Core PostgreSQL regressions against a clean, disposable PostgreSQL
# container. This fixture is never connected to the repository's configured
# database or to production.
ROOT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
CORE_DIR="$ROOT_DIR/services/core"
CONTAINER="vidi-core-dns-log-test-${PPID}-$$"
DB_USER="vidi_test"
DB_PASSWORD="vidi_test_password"
DB_NAME="vidi_test"

cleanup() {
	docker rm -f "$CONTAINER" >/dev/null 2>&1 || true
}
trap cleanup EXIT

docker run --rm -d \
	--name "$CONTAINER" \
	-e POSTGRES_USER="$DB_USER" \
	-e POSTGRES_PASSWORD="$DB_PASSWORD" \
	-e POSTGRES_DB="$DB_NAME" \
	-p 127.0.0.1::5432 \
	postgres:16-alpine >/dev/null

port=""
for _ in $(seq 1 30); do
	if docker exec "$CONTAINER" pg_isready -U "$DB_USER" -d "$DB_NAME" >/dev/null 2>&1; then
		port="$(docker port "$CONTAINER" 5432/tcp | awk -F: 'NR == 1 { print $NF }')"
		break
	fi
	sleep 1
done

if [[ -z "$port" ]]; then
	echo "disposable PostgreSQL did not become ready" >&2
	docker logs "$CONTAINER" >&2 || true
	exit 1
fi

export VIDI_TEST_POSTGRES_URL="postgres://${DB_USER}:${DB_PASSWORD}@127.0.0.1:${port}/${DB_NAME}?sslmode=disable"
cd "$CORE_DIR"
go test -tags=integration ./internal/api -run '^Test(DNSLogPostgresActivityPersistence|EnrollPostgresHistoryPreserved|IncidentsPostgres.*)$' -count=1
