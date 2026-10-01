#!/bin/sh
set -eu

database="${NANOMDM_POSTGRES_DB:-nanomdm}"
runtime_role="${NANOMDM_POSTGRES_USER:-nanomdm}"
runtime_password="${NANOMDM_POSTGRES_PASSWORD:-}"
reader_role="${NANOMDM_READER_USER:-vidi_core_nanomdm}"
reader_password="${NANOMDM_READER_PASSWORD:-}"
expected_version="v0.9.0"

validate_identifier() {
    name="$1"
    value="$2"
    case "$value" in
        ""|[0-9]*|*[!A-Za-z0-9_]*)
            echo "$name must be a PostgreSQL identifier containing only letters, digits, and underscores" >&2
            exit 1
            ;;
    esac
}

require_secret() {
    name="$1"
    value="$2"
    if [ -z "$value" ]; then
        echo "$name is required" >&2
        exit 1
    fi
}

validate_identifier NANOMDM_POSTGRES_DB "$database"
validate_identifier NANOMDM_POSTGRES_USER "$runtime_role"
validate_identifier NANOMDM_READER_USER "$reader_role"
require_secret NANOMDM_POSTGRES_PASSWORD "$runtime_password"
require_secret NANOMDM_READER_PASSWORD "$reader_password"

ready_attempt=0
until pg_isready --dbname=postgres --quiet; do
    ready_attempt=$((ready_attempt + 1))
    if [ "$ready_attempt" -ge 60 ]; then
        echo "PostgreSQL did not become ready for NanoMDM initialization within 120 seconds" >&2
        exit 1
    fi
    sleep 2
done

psql --dbname=postgres --set=ON_ERROR_STOP=1 \
    --set=runtime_role="$runtime_role" \
    --set=runtime_password="$runtime_password" \
    --set=reader_role="$reader_role" \
    --set=reader_password="$reader_password" <<'SQL'
SELECT format(
    'CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD %L',
    :'runtime_role', :'runtime_password'
)
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'runtime_role') \gexec
SELECT format(
    'ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD %L',
    :'runtime_role', :'runtime_password'
) \gexec
SELECT format(
    'CREATE ROLE %I LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD %L',
    :'reader_role', :'reader_password'
)
WHERE NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = :'reader_role') \gexec
SELECT format(
    'ALTER ROLE %I WITH LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD %L',
    :'reader_role', :'reader_password'
) \gexec
SQL

psql --dbname=postgres --set=ON_ERROR_STOP=1 \
    --set=database="$database" --set=runtime_role="$runtime_role" <<'SQL'
SELECT format('CREATE DATABASE %I OWNER %I', :'database', :'runtime_role')
WHERE NOT EXISTS (SELECT 1 FROM pg_database WHERE datname = :'database') \gexec
SELECT format('ALTER DATABASE %I OWNER TO %I', :'database', :'runtime_role') \gexec
SQL

# PostgreSQL grants CONNECT to PUBLIC by default. Remove that default across this
# application-owned cluster, then explicitly allow the two NanoMDM roles only on
# the NanoMDM database. The Compose application role is the cluster owner.
psql --dbname=postgres --set=ON_ERROR_STOP=1 --set=database="$database" \
    --set=runtime_role="$runtime_role" --set=reader_role="$reader_role" <<'SQL'
SELECT format('REVOKE CONNECT ON DATABASE %I FROM PUBLIC', datname)
FROM pg_database \gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO %I', :'database', :'runtime_role') \gexec
SELECT format('GRANT CONNECT ON DATABASE %I TO %I', :'database', :'reader_role') \gexec
SQL

marker="$(psql --dbname="$database" --tuples-only --no-align --command="SELECT to_regclass('public.nanomdm_schema_meta')")"
if [ "$marker" = "nanomdm_schema_meta" ]; then
    installed_version="$(psql --dbname="$database" --tuples-only --no-align --set=ON_ERROR_STOP=1 --command="SELECT version FROM nanomdm_schema_meta")"
    if [ "$installed_version" != "$expected_version" ]; then
        echo "unsupported NanoMDM schema version: expected $expected_version, found $installed_version" >&2
        exit 1
    fi
else
    PGUSER="$runtime_role" PGPASSWORD="$runtime_password" psql \
        --dbname="$database" \
        --set=ON_ERROR_STOP=1 \
        --single-transaction \
        --file=/usr/local/share/nanomdm/schema.sql \
        --command="CREATE TABLE nanomdm_schema_meta (version TEXT PRIMARY KEY, installed_at TIMESTAMPTZ NOT NULL DEFAULT NOW()); INSERT INTO nanomdm_schema_meta (version) VALUES ('v0.9.0');"
fi

for table in devices users enrollments commands command_results enrollment_queue push_certs cert_auth_associations nanomdm_schema_meta; do
    relation="$(psql --dbname="$database" --tuples-only --no-align --set=ON_ERROR_STOP=1 --command="SELECT to_regclass('public.$table')")"
    if [ "$relation" != "$table" ]; then
        echo "NanoMDM schema is missing required table: $table" >&2
        exit 1
    fi
done

psql --dbname="$database" --set=ON_ERROR_STOP=1 \
    --set=runtime_role="$runtime_role" --set=reader_role="$reader_role" --set=database="$database" <<'SQL'
REVOKE ALL ON SCHEMA public FROM PUBLIC;
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM PUBLIC;
REVOKE ALL ON ALL SEQUENCES IN SCHEMA public FROM PUBLIC;
SELECT format('GRANT USAGE ON SCHEMA public TO %I', :'runtime_role') \gexec
SELECT format('GRANT ALL PRIVILEGES ON ALL TABLES IN SCHEMA public TO %I', :'runtime_role') \gexec
SELECT format('GRANT ALL PRIVILEGES ON ALL SEQUENCES IN SCHEMA public TO %I', :'runtime_role') \gexec
SELECT format('GRANT USAGE ON SCHEMA public TO %I', :'reader_role') \gexec
SELECT format('GRANT SELECT (id, identity_cert) ON TABLE devices TO %I', :'reader_role') \gexec
SELECT format('ALTER ROLE %I IN DATABASE %I SET timezone TO %L', :'runtime_role', :'database', 'UTC') \gexec
-- BEGIN COMPLIANCE RESULT CLOCK
-- NanoMDM v0.9.0 writes CURRENT_TIMESTAMP into timezone-less columns. Drain
-- old writers before this upgrade and restart with the explicit UTC DSN.
-- The marker is immutable across mdm-init reruns; pre-marker scans are unknown.
ALTER TABLE nanomdm_schema_meta ADD COLUMN IF NOT EXISTS compliance_clock_started_at TIMESTAMPTZ;
UPDATE nanomdm_schema_meta SET compliance_clock_started_at=clock_timestamp() WHERE compliance_clock_started_at IS NULL;
-- Restrict result recovery to app lists and Vidi-marked remediation commands.
-- No profile bodies or credentials enter this reader view.
CREATE OR REPLACE VIEW vidi_app_compliance_queue AS
 SELECT q.id,c.command_uuid,q.active,r.status,r.result,
 CASE WHEN isfinite(r.updated_at) THEN r.updated_at AT TIME ZONE 'UTC' END AS result_observed_at,
 m.compliance_clock_started_at
 FROM enrollment_queue q JOIN commands c ON c.command_uuid=q.command_uuid
 LEFT JOIN command_results r ON r.id=q.id AND r.command_uuid=q.command_uuid
 CROSS JOIN nanomdm_schema_meta m
 WHERE c.request_type='InstalledApplicationList' OR
 (c.request_type IN ('InstallApplication','ManagedApplicationList','RemoveApplication') AND c.command LIKE '%<!--vidi-app-remediation-v1-->%');
-- END COMPLIANCE RESULT CLOCK
SELECT format('GRANT SELECT ON vidi_app_compliance_queue TO %I', :'reader_role') \gexec
-- BEGIN DEVICE OPERATION RECOVERY
-- Trusted ordinary command recovery never exposes InstallProfile archives.
CREATE OR REPLACE VIEW vidi_device_operation_queue AS
 SELECT q.id,c.command_uuid,q.active,r.status,r.result
 FROM enrollment_queue q JOIN commands c ON c.command_uuid=q.command_uuid
 LEFT JOIN command_results r ON r.id=q.id AND r.command_uuid=q.command_uuid
 WHERE c.request_type IN ('InstalledApplicationList','DeviceInformation','ProfileList','DeviceLock','RemoveProfile');
-- END DEVICE OPERATION RECOVERY
SELECT format('GRANT SELECT ON vidi_device_operation_queue TO %I', :'reader_role') \gexec
SQL

# Additive, replay-safe hook; encrypted Relay commands require this image/schema.
psql --dbname="$database" --set=ON_ERROR_STOP=1 --file=/usr/local/share/nanomdm/relay-storage.sql
psql --dbname="$database" --set=ON_ERROR_STOP=1 --set=reader_role="$reader_role" <<'SQL'
SELECT format('GRANT SELECT ON vidi_relay_queue TO %I', :'reader_role') \gexec
SELECT format('GRANT EXECUTE ON FUNCTION vidi_cancel_relay_command(text,text) TO %I', :'reader_role') \gexec
SQL

# Native Secure Lock cancellation and bounded result history.
psql --dbname="$database" --set=ON_ERROR_STOP=1 --file=/usr/local/share/nanomdm/secure-lock-storage.sql
psql --dbname="$database" --set=ON_ERROR_STOP=1 --set=reader_role="$reader_role" <<'SQL'
SELECT format('GRANT EXECUTE ON FUNCTION vidi_cancel_lock_command(text,text) TO %I', :'reader_role') \gexec
SQL
