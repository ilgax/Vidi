#!/bin/sh
set -eu

attempt=1
while ! alembic upgrade head; do
    if [ "$attempt" -ge 10 ]; then
        echo "All migration attempts failed - refusing to start" >&2
        exit 1
    fi
    echo "Migration failed, retrying in 3s..." >&2
    attempt=$((attempt + 1))
    sleep 3
done

exec uvicorn app.main:app --host 0.0.0.0 --port 8000
