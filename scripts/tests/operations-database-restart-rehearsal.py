#!/usr/bin/env python3
"""Exercise database restart primitives with real PostgreSQL and synthetic writers.

The full controller, backup admission and replay paths have separate tests. This
fixture proves actual Docker identities, writer shutdown, SQL startup evidence,
native container health and retained data without touching an existing project.
"""

import json
import os
import subprocess
import sys
import tempfile
import time
import uuid
from pathlib import Path
from types import SimpleNamespace

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "services/operations"))
from vidi_ops.contracts import SERVICES
from vidi_ops.database import command
from vidi_ops.executor import Runner
from vidi_ops.maintenance import HostMaintenance

IMAGE = "timescale/timescaledb:latest-pg16@sha256:75d58b53f3337a6babd3a1cce5e503f2300bdede62dd7d743651deb1a95b6d76"


def main():
    if os.environ.get("VIDI_TEST_DOCKER_CONTEXT"):
        os.environ["DOCKER_CONTEXT"] = os.environ["VIDI_TEST_DOCKER_CONTEXT"]
    project = "vidi-db-restart-" + uuid.uuid4().hex
    password = uuid.uuid4().hex
    runner = Runner(ROOT)
    with tempfile.TemporaryDirectory(prefix=project) as temporary:
        root = Path(temporary)
        path = root / "compose.json"
        relay_path = root / "relay.json"
        relay_writer = (
            "trap 'exit 0' TERM INT; while true; do psql -X -q -v ON_ERROR_STOP=1 "
            "-c \"INSERT INTO maintenance_writer(service) VALUES ('relay')\" || exit 1; "
            "sleep 1; done"
        )
        services = {
            "postgres": {
                "image": IMAGE,
                "restart": "unless-stopped",
                "mem_limit": "512m",
                "cpus": 1,
                "environment": {
                    "POSTGRES_USER": "fixture",
                    "POSTGRES_DB": "fixture",
                    "POSTGRES_PASSWORD": password,
                },
                "command": [
                    "postgres",
                    "-c",
                    "shared_buffers=64MB",
                    "-c",
                    "max_worker_processes=8",
                    "-c",
                    "timescaledb.max_background_workers=4",
                ],
                "healthcheck": {
                    "test": [
                        "CMD",
                        "pg_isready",
                        "-h",
                        "127.0.0.1",
                        "-U",
                        "fixture",
                        "-d",
                        "fixture",
                    ],
                    "interval": "1s",
                    "timeout": "2s",
                    "retries": 60,
                },
            }
        }
        for service in SERVICES:
            if service in {"postgres", "relay"}:
                continue
            services[service] = {
                "image": IMAGE,
                "restart": "unless-stopped",
                "mem_limit": "64m",
                "cpus": 0.25,
                "environment": {
                    "PGHOST": "postgres",
                    "PGUSER": "fixture",
                    "PGDATABASE": "fixture",
                    "PGPASSWORD": password,
                },
                "entrypoint": ["sh", "-c"],
                "command": [
                    "trap 'exit 0' TERM INT; while true; do psql -X -q -v ON_ERROR_STOP=1 -c \"INSERT INTO maintenance_writer(service) VALUES ('"
                    + service
                    + "')\" || exit 1; sleep 1; done"
                ],
            }
        path.write_text(
            json.dumps(
                {"services": services, "networks": {"default": {"internal": True}}}
            ),
            encoding="utf-8",
        )
        # Relay runs as its own Compose project on the base project's network,
        # exactly like production's deploy/relay.compose.yml.
        relay_path.write_text(
            json.dumps(
                {
                    "services": {
                        "relay": {
                            "image": IMAGE,
                            "restart": "unless-stopped",
                            "mem_limit": "64m",
                            "cpus": 0.25,
                            "environment": {
                                "PGHOST": "postgres",
                                "PGUSER": "fixture",
                                "PGDATABASE": "fixture",
                                "PGPASSWORD": password,
                            },
                            "entrypoint": ["sh", "-c"],
                            "command": [relay_writer],
                        }
                    },
                    "networks": {
                        "default": {"external": True, "name": project + "_default"}
                    },
                }
            ),
            encoding="utf-8",
        )

        def compose(*args):
            return ["docker", "compose", "-p", project, "-f", str(path), *args]

        def relay_compose(*args):
            return [
                "docker",
                "compose",
                "-p",
                project + "-relay",
                "-f",
                str(relay_path),
                *args,
            ]

        def compose_for_service(service, *args):
            return relay_compose(*args) if service == "relay" else compose(*args)

        def checked(args, **kwargs):
            code, output = runner.run(args, **kwargs)
            if code:
                raise RuntimeError("Disposable database restart fixture command failed")
            return output.strip()

        worker = HostMaintenance(
            SimpleNamespace(
                root=root,
                state=root,
                runner=runner,
                compose=compose,
                relay_compose=relay_compose,
                compose_for_service=compose_for_service,
            )
        )
        try:
            checked(compose("up", "-d", "--wait", "postgres"), timeout=120)
            checked(
                command(
                    compose, "CREATE TABLE maintenance_writer(service text NOT NULL)"
                )
            )
            checked(
                compose(
                    "up", "-d", *[s for s in SERVICES if s not in {"postgres", "relay"}]
                ),
                timeout=120,
            )
            checked(relay_compose("up", "-d"), timeout=120)
            for _ in range(60):
                if (
                    checked(
                        command(
                            compose,
                            "SELECT count(DISTINCT service) FROM maintenance_writer",
                        )
                    )
                    == "6"
                ):
                    break
                time.sleep(0.5)
            else:
                raise RuntimeError("Synthetic writers did not all reach PostgreSQL")
            receipt = {"containers": worker.containers()}
            before = worker.database_process()
            worker.stop_writers(runner.run)
            worker.check_containers(receipt, writers_only=True, stopped=True)
            count = checked(command(compose, "SELECT count(*) FROM maintenance_writer"))
            worker.stop_postgres(runner.run)
            worker.check_containers(receipt, stopped=True)
            worker.start_postgres(runner.run, receipt)
            after = worker.database_process()
            assert before != after, "A new PostgreSQL process must be observed"
            assert (
                checked(command(compose, "SELECT count(*) FROM maintenance_writer"))
                == count
            )
            worker.check_containers(receipt, writers_only=True, stopped=True)
            # Replaying the retained-container startup is idempotent.
            worker.start_postgres(runner.run, receipt)
            assert worker.database_process() == after
            assert worker.postgres_health(receipt) == "healthy"
            checked(compose("start", *worker.WRITER_SERVICES))
            checked(relay_compose("start", "relay"))
            for _ in range(60):
                if int(
                    checked(command(compose, "SELECT count(*) FROM maintenance_writer"))
                ) > int(count):
                    break
                time.sleep(0.5)
            else:
                raise RuntimeError("Synthetic writers did not resume")
            worker.check_containers(receipt)
            print(
                "PASS: actual writer drain, clean PostgreSQL stop, retained container/data, fresh process and healthy restart; replay did not restart again; synthetic writers resumed"
            )
        finally:
            # These freshly generated files/projects own all containers, their
            # private internal network and anonymous fixture volumes. No host
            # ports exist. Stop the Relay project before its shared network.
            relay_result = subprocess.run(
                relay_compose("down", "--volumes"),
                capture_output=True,
                timeout=120,
                check=False,
            )
            result = subprocess.run(
                compose("down", "--volumes"),
                capture_output=True,
                timeout=120,
                check=False,
            )
            if relay_result.returncode or result.returncode:
                raise RuntimeError("Disposable database restart cleanup failed")


if __name__ == "__main__":
    main()
