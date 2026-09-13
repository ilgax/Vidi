#!/usr/bin/env python3
"""Exercise the actual Docker/psql executor transport on a disposable database."""

import os
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "services/operations"))
from vidi_ops import database_policies
from vidi_ops.database import command
from vidi_ops.executor import Runner

IMAGE = "timescale/timescaledb:latest-pg16@sha256:75d58b53f3337a6babd3a1cce5e503f2300bdede62dd7d743651deb1a95b6d76"


def main():
    docker = ["docker"]
    if os.environ.get("VIDI_TEST_DOCKER_CONTEXT"):
        docker += ["--context", os.environ["VIDI_TEST_DOCKER_CONTEXT"]]
    name = "vidi-policy-test-" + uuid.uuid4().hex
    container = None

    def cli(*args):
        result = subprocess.run(
            docker + list(args),
            text=True,
            capture_output=True,
            timeout=120,
            check=False,
        )
        if result.returncode:
            raise RuntimeError("Disposable Docker fixture command failed")
        return result.stdout.strip()

    try:
        container = cli(
            "run",
            "--rm",
            "-d",
            "--network",
            "none",
            "--name",
            name,
            "--memory",
            "768m",
            "--cpus",
            "1",
            "-e",
            "POSTGRES_USER=vidi_policy_test",
            "-e",
            "POSTGRES_DB=vidi_policy_test",
            "-e",
            "POSTGRES_PASSWORD=" + uuid.uuid4().hex,
            IMAGE,
            "postgres",
            "-c",
            "shared_buffers=64MB",
            "-c",
            "max_worker_processes=8",
            "-c",
            "timescaledb.max_background_workers=4",
        )

        def compose(*args):
            if args[:3] != ("exec", "-T", "postgres"):
                raise ValueError("Only the fixture PostgreSQL exec is supported")
            return docker + ["exec", "-i", container] + list(args[3:])

        runner = Runner(ROOT)
        for _ in range(60):
            code, _ = runner.run(
                docker
                + [
                    "exec",
                    container,
                    "pg_isready",
                    "-h",
                    "127.0.0.1",
                    "-U",
                    "vidi_policy_test",
                    "-d",
                    "vidi_policy_test",
                ],
                timeout=5,
            )
            if code == 0:
                break
            time.sleep(0.5)
        else:
            raise RuntimeError("Disposable TimescaleDB did not become ready")
        code, _ = runner.run(
            command(
                compose,
                """CREATE TABLE dns_logs(device_id uuid NOT NULL, queried_at timestamptz NOT NULL);
SELECT create_hypertable('dns_logs','queried_at',chunk_time_interval=>interval '1 day');
INSERT INTO dns_logs VALUES (gen_random_uuid(),now()-interval '45 days'),(gen_random_uuid(),now()-interval '1 day');""",
            )
        )
        if code:
            raise RuntimeError("Fixture schema initialization failed")
        with tempfile.TemporaryDirectory(prefix=name) as temporary:
            state = Path(temporary)
            for kind in ("compression", "retention"):
                inspected = database_policies.inspect(runner, compose, state, "fixture")
                assert inspected["available"] and inspected["retention_eligible"] == 1
                result = database_policies.repair(
                    runner,
                    compose,
                    state,
                    "fixture",
                    {
                        "inspection_id": inspected["inspection_id"],
                        "policy": kind,
                    },
                )
                assert result["exit_code"] == 0, result
                policy = next(
                    p for p in result["data"]["policies"] if p["kind"] == kind
                )
                assert policy["ready"] and policy["last_run"] == "Unknown"
            code, count = runner.run(command(compose, "SELECT count(*) FROM dns_logs"))
            assert code == 0 and count.strip() == "2"
        print(
            "PASS: actual executor Docker/psql policy inspection and both repairs; no synchronous history deletion; bounded JSON transport"
        )
    finally:
        if container:
            # Remove only the exact identity returned by this fixture creation.
            cli("rm", "-f", "-v", container)


if __name__ == "__main__":
    main()
