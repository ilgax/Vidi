#!/bin/sh
set -eu

database="${NANOMDM_POSTGRES_DB:-nanomdm}"
case "$database" in
    *[!A-Za-z0-9_]*)
        echo "NANOMDM_POSTGRES_DB must contain only letters, digits, and underscores" >&2
        exit 1
        ;;
esac

if [ "$(psql --dbname=postgres --tuples-only --no-align --command="SELECT 1 FROM pg_database WHERE datname = '$database'")" != "1" ]; then
    createdb --maintenance-db=postgres "$database"
fi

marker="$(psql --dbname="$database" --tuples-only --no-align --command="SELECT to_regclass('public.nanomdm_schema_meta')")"
if [ "$marker" != "nanomdm_schema_meta" ]; then
    psql \
        --dbname="$database" \
        --set=ON_ERROR_STOP=1 \
        --single-transaction \
        --file=/usr/local/share/nanomdm/schema.sql \
        --command="CREATE TABLE nanomdm_schema_meta (version TEXT PRIMARY KEY, installed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()); INSERT INTO nanomdm_schema_meta (version) VALUES ('v0.9.0');"
fi
