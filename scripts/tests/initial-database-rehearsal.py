#!/usr/bin/env python3
"""Exercise the deployed first-install protection against actual Timescale catalogs."""

import os
import subprocess
import time
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
IMAGE = "timescale/timescaledb:latest-pg16@sha256:75d58b53f3337a6babd3a1cce5e503f2300bdede62dd7d743651deb1a95b6d76"


def main():
    docker = ["docker"]
    if os.environ.get("VIDI_TEST_DOCKER_CONTEXT"):
        docker += ["--context", os.environ["VIDI_TEST_DOCKER_CONTEXT"]]
    name = "vidi-initial-database-" + uuid.uuid4().hex
    script = (ROOT / "deploy/production/deploy.sh").read_text(encoding="utf-8")
    marker = "<<'SQL_INITIAL_DATABASE'\n"
    assert script.count(marker) == 1
    guard = script.split(marker, 1)[1].split("\nSQL_INITIAL_DATABASE", 1)[0]
    assert "ON_ERROR_STOP=1 --quiet --tuples-only --no-align" in script
    created = False

    def sql(statement):
        result = subprocess.run(
            docker + [
                "exec", "-i", name, "psql", "--set", "ON_ERROR_STOP=1", "--quiet",
                "--tuples-only", "--no-align", "--username=fixture", "--dbname=initial_test",
            ],
            input=statement, text=True, capture_output=True, timeout=40, check=False,
        )
        if result.returncode:
            raise RuntimeError("Isolated initial-database SQL failed: " + result.stderr[-3000:])
        return result.stdout.strip()

    def expect(label, empty):
        actual = sql(guard)
        assert actual == ("t" if empty else "f"), (label, actual)
        print("PASS: " + label, flush=True)

    try:
        result = subprocess.run(
            docker + [
                "run", "--detach", "--pull", "never", "--name", name,
                "--label", "io.vidi.test=initial-database", "--network", "none",
                "--mount", "type=tmpfs,destination=/var/lib/postgresql/data,tmpfs-size=536870912",
                "--env", "POSTGRES_USER=fixture", "--env", "POSTGRES_DB=initial_test",
                "--env", "POSTGRES_PASSWORD=" + uuid.uuid4().hex,
                IMAGE, "postgres", "-c", "shared_buffers=64MB", "-c", "max_worker_processes=8",
                "-c", "timescaledb.max_background_workers=4",
            ], capture_output=True, text=True, timeout=90, check=False,
        )
        if result.returncode:
            raise RuntimeError("Could not start the isolated, preloaded Timescale image")
        created = True
        for _ in range(60):
            # The image first starts a Unix-socket-only server to initialize
            # TimescaleDB, then stops it and starts the final TCP server.
            # A successful SQL query against the temporary server is not a
            # readiness signal for the assertions below.
            ready = subprocess.run(
                docker + [
                    "exec", name, "pg_isready", "--host=127.0.0.1", "--port=5432",
                    "--username=fixture", "--dbname=initial_test",
                ], capture_output=True, text=True, timeout=10, check=False,
            )
            if ready.returncode:
                time.sleep(1)
                continue
            try:
                if sql("SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname='timescaledb');") == "t":
                    break
            except RuntimeError:
                pass
            time.sleep(1)
        else:
            raise RuntimeError("Isolated Timescale initialization did not finish")

        assert int(sql("SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE c.relkind='r' AND n.nspname='_timescaledb_catalog';")) > 0
        expect("fresh Timescale catalogs are admissible", True)
        sql("CREATE TABLE user_data (id integer);")
        expect("even an empty user table blocks first-install bypass", False)
        sql("INSERT INTO user_data VALUES (42);")
        expect("existing application rows remain protected", False)
        assert sql("SELECT id FROM user_data;") == "42"
        sql("DROP TABLE user_data;")
        sql("CREATE TABLE _timescaledb_internal.user_data (id integer);")
        expect("a table in an internal-named schema is still user data", False)
        sql("DROP TABLE _timescaledb_internal.user_data;")
        sql("CREATE MATERIALIZED VIEW user_data AS SELECT 42 AS id;")
        expect("materialized data blocks first-install bypass", False)
        sql("DROP MATERIALIZED VIEW user_data;")
        sql("INSERT INTO _timescaledb_catalog.metadata(key,value,include_in_telemetry) VALUES ('fixture_user_setting','retained',false);")
        expect("non-default extension configuration is protected", False)
        assert sql("SELECT value FROM _timescaledb_catalog.metadata WHERE key='fixture_user_setting';") == "retained"
        sql("DELETE FROM _timescaledb_catalog.metadata WHERE key='fixture_user_setting';")
        sql("CREATE DATABASE another_database TEMPLATE template0;")
        expect("another database blocks first-install bypass", False)
        sql("DROP DATABASE another_database;")
        expect("only pristine extension state remains after fixture cleanup", True)

        sql("CREATE FUNCTION fixture_job(integer,jsonb) RETURNS void LANGUAGE plpgsql AS $$ BEGIN NULL; END $$;")
        job_id = sql("SELECT add_job('fixture_job','1 hour'::interval,initial_start=>now()+interval '1 day');")
        assert job_id.isdecimal()
        expect("a user background job is protected without any user table", False)
        assert sql("SELECT count(*) FROM timescaledb_information.jobs WHERE job_id=" + job_id + ";") == "1"
        sql("SELECT delete_job(" + job_id + "); DROP FUNCTION fixture_job(integer,jsonb);")
        expect("advanced extension sequences preserve evidence of prior use", False)

        # All relations belong to this disposable container, which is removed below.
        sql("DROP EXTENSION timescaledb CASCADE;")
        expect("a plain PostgreSQL database remains admissible", True)
        sql("CREATE SEQUENCE user_sequence;")
        expect("plain PostgreSQL user sequence is retained state", False)
    finally:
        if created:
            owner = subprocess.check_output(
                docker + ["inspect", "--format", '{{index .Config.Labels "io.vidi.test"}}', name],
                text=True, timeout=30,
            ).strip()
            assert owner == "initial-database"
            subprocess.run(docker + ["rm", "--force", name], check=True, capture_output=True, timeout=60)


if __name__ == "__main__":
    main()
