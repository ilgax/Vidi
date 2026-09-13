#!/usr/bin/env python3
"""Actual Compose/SQL/container evidence with disposable synthetic application hosts."""

import json
import os
import sys
import tempfile
import uuid
from pathlib import Path
from types import SimpleNamespace

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "services/operations"))
from vidi_ops import pool_budget
from vidi_ops.configuration import atomic_write, stage
from vidi_ops.contracts import canonical, digest
from vidi_ops.database import command
from vidi_ops.executor import Runner

IMAGE = "timescale/timescaledb:latest-pg16@sha256:75d58b53f3337a6babd3a1cce5e503f2300bdede62dd7d743651deb1a95b6d76"


def main():
    if os.environ.get("VIDI_TEST_DOCKER_CONTEXT"):
        os.environ["DOCKER_CONTEXT"] = os.environ["VIDI_TEST_DOCKER_CONTEXT"]
    project = "vidi-pool-review-" + uuid.uuid4().hex
    with tempfile.TemporaryDirectory(prefix=project) as temporary:
        root = Path(temporary)
        (root / ".deploy").mkdir()
        state = root / "state"
        state.mkdir()
        (root / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2\n")
        values = {
            key: str(value)
            for settings in pool_budget.POOLS.values()
            for key, value in settings.items()
        }
        environment = root / ".env"
        environment.write_text(
            "\n".join(key + "=" + value for key, value in values.items())
            + "\nSECRET_KEY=private-pool-canary\n",
            encoding="utf-8",
        )
        services = {
            name: {"image": IMAGE, "env_file": "${DAY2_ENV_FILE:-.env}"}
            for name in pool_budget.POOLS
        }
        services["postgres"] = {
            "image": IMAGE,
            "mem_limit": "512m",
            "cpus": 1,
            "environment": {
                "POSTGRES_USER": "fixture",
                "POSTGRES_DB": "fixture",
                "POSTGRES_PASSWORD": uuid.uuid4().hex,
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
        (root / "docker-compose.yml").write_text(
            json.dumps(
                {
                    "name": project,
                    "services": services,
                    "networks": {"default": {"internal": True}},
                }
            ),
            encoding="utf-8",
        )
        runner = Runner(root)

        def compose(*args):
            return [
                "docker",
                "compose",
                "--env-file",
                ".env",
                "--env-file",
                ".deploy/image-tag.env",
                "-f",
                "docker-compose.yml",
                *args,
            ]

        def checked(args, **kwargs):
            code, output = runner.run(args, **kwargs)
            if code:
                raise RuntimeError("Disposable pool-budget fixture command failed")
            return output.strip()

        adapter = SimpleNamespace(
            root=root,
            state=state,
            runner=runner,
            compose=compose,
            revision=lambda: digest(environment.read_text()),
        )
        containers = {}

        def application(name):
            return checked(
                [
                    "docker",
                    "run",
                    "-d",
                    "--network",
                    "none",
                    "--memory",
                    "64m",
                    "--cpus",
                    "0.25",
                    "--label",
                    "com.docker.compose.project=" + project,
                    "--label",
                    "com.docker.compose.service=" + name,
                    "--label",
                    "com.docker.compose.oneoff=False",
                    "--label",
                    "com.docker.compose.config-hash=fixture",
                    "--env-file",
                    str(environment),
                    "--entrypoint",
                    "sleep",
                    IMAGE,
                    "600",
                ]
            )

        try:
            checked(compose("up", "-d", "--wait", "postgres"), timeout=120)
            # The image may tune its default ceiling for this small container.
            # Establish an explicit fixture baseline before exercising the
            # product procedure, which never changes the database ceiling.
            checked(command(compose, "ALTER SYSTEM SET max_connections=100"))
            checked(compose("restart", "postgres"), timeout=60)
            checked(compose("up", "-d", "--wait", "postgres"), timeout=120)
            for name in pool_budget.POOLS:
                containers[name] = application(name)
            data = pool_budget.inspect(adapter, {"CORE_DB_MAX_CONNS": "15"})
            assert data["configured"]["total"] == data["running"]["total"] == 37
            assert data["safe"] and data["proposed"]["total"] == 40
            assert "private-pool-canary" not in canonical(data)
            assert len(canonical(data)) < 16384
            changes = pool_budget.consume(adapter, data["inspection_id"])
            _previous, candidate = stage(environment, changes)
            atomic_write(environment, candidate)
            assert pool_budget.verify_applied(adapter, changes)["outcome_unknown"]
            checked(["docker", "rm", "-f", "-v", containers.pop("core")])
            containers["core"] = application("core")
            verified = pool_budget.verify_applied(adapter, changes)
            assert (
                verified["exit_code"] == 0
                and verified["data"]["running"]["total"] == 40
            )
            valid = environment.read_bytes()
            environment.write_text(
                environment.read_text().replace(
                    "CORE_DB_MAX_CONNS=15",
                    "CORE_DB_MAX_CONNS=private-invalid-pool-canary",
                )
            )
            repair = pool_budget.inspect(adapter, {})
            assert repair["configured"]["total"] is None and repair["safe"]
            assert "private-invalid-pool-canary" not in canonical(repair)
            assert (
                pool_budget.consume(adapter, repair["inspection_id"])[
                    "CORE_DB_MAX_CONNS"
                ]
                == "12"
            )
            atomic_write(environment, valid)
            reviewed = pool_budget.inspect(adapter, {})
            # A lower limit on this disposable database proves admission uses
            # current server state and rejects a review from the prior process.
            checked(command(compose, "ALTER SYSTEM SET max_connections=45"))
            checked(compose("restart", "postgres"), timeout=60)
            checked(compose("up", "-d", "--wait", "postgres"), timeout=120)
            try:
                pool_budget.consume(adapter, reviewed["inspection_id"])
            except ValueError:
                pass
            else:
                raise AssertionError("Changed database capacity must invalidate review")
            blocked = pool_budget.inspect(adapter, {})
            assert blocked["live"]["maximum"] == 45 and not blocked["safe"]
            print(
                "PASS: private actual Compose preview, live PostgreSQL headroom, observed container settings, stale effective-state rejection, matching replacement verification and changed server/ceiling rejection; synthetic applications only"
            )
        finally:
            for identity in containers.values():
                checked(["docker", "rm", "-f", "-v", identity])
            checked(compose("down", "--volumes"), timeout=120)


if __name__ == "__main__":
    main()
