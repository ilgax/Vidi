#!/usr/bin/env python3
"""Verify that a timed-out PostgreSQL health check cannot trigger database recovery.

The negative control drops the production command's exec prefix. A private socket
accepts probe connections without answering, forcing the same timeout in both
cases. Only the shell control should orphan a probe to the PostgreSQL postmaster.
No host ports, application data, external endpoint or Docker socket is mounted.
"""

import argparse
import json
import re
import subprocess
import time
import uuid
from pathlib import Path

import yaml

ROOT = Path(__file__).resolve().parents[2]
LISTENER = """import socket
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(('0.0.0.0', 6543))
s.listen(100)
clients = []
while True:
    connection, _ = s.accept()
    clients.append(connection)
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--docker-context")
    parser.add_argument("--postgres-image", default="postgres:16-bookworm")
    parser.add_argument("--python-image", default="python:3.12-slim")
    parser.add_argument("--output", type=Path)
    args = parser.parse_args()
    command = yaml.safe_load((ROOT / "docker-compose.yml").read_text())["services"][
        "postgres"
    ]["healthcheck"]["test"]
    assert command[0] == "CMD-SHELL" and command[1].startswith("exec pg_isready ")
    assert "-h 127.0.0.1" in command[1]
    probe = (
        command[1].replace("$$", "$").replace("127.0.0.1", "silent") + " -p 6543 -t 3"
    )
    prefix = "vidi-probe-" + uuid.uuid4().hex[:12]
    network = prefix + "-net"
    names = [prefix + "-silent", prefix + "-shell", prefix + "-exec"]
    created = []
    cli = ["docker"]
    if args.docker_context:
        cli += ["--context", args.docker_context]

    def docker(*arguments, check=True):
        return subprocess.run(
            [*cli, *arguments],
            capture_output=True,
            text=True,
            check=check,
            timeout=240,
        )

    try:
        docker("network", "create", "--internal", network)
        docker(
            "run",
            "-d",
            "--rm",
            "--name",
            names[0],
            "--network",
            network,
            "--network-alias",
            "silent",
            "--entrypoint",
            "python3",
            args.python_image,
            "-u",
            "-c",
            LISTENER,
        )
        created.append(names[0])
        for name, health_command in [
            (names[1], probe.removeprefix("exec ")),
            (names[2], probe),
        ]:
            docker(
                "run",
                "-d",
                "--rm",
                "--name",
                name,
                "--network",
                network,
                "-e",
                "POSTGRES_USER=postgres",
                "-e",
                "POSTGRES_DB=postgres",
                "-e",
                "POSTGRES_PASSWORD=disposable-probe-test",
                "--health-cmd",
                health_command,
                "--health-interval",
                "3s",
                "--health-timeout",
                "1s",
                "--health-retries",
                "2",
                args.postgres_image,
            )
            created.append(name)
        started = time.monotonic()
        evidence = {}
        while time.monotonic() - started < 120:
            for name in names[1:]:
                log_result = docker("logs", name)
                logs = log_result.stdout + log_result.stderr
                health = json.loads(
                    docker("inspect", "--format", "{{json .State.Health}}", name).stdout
                )
                evidence[name] = {
                    "probe_timeout": any(
                        "timeout" in entry["Output"] for entry in health["Log"]
                    ),
                    "server_exit_2": bool(
                        re.search(r"server process .*exited with exit code 2", logs)
                    ),
                    "recovery_cycles": logs.count("reinitializing"),
                    "initialized": "PostgreSQL init process complete" in logs,
                }
            if (
                time.monotonic() - started >= 35
                and evidence[names[1]]["server_exit_2"]
                and all(
                    row["probe_timeout"] and row["initialized"]
                    for row in evidence.values()
                )
            ):
                break
            time.sleep(3)
        result = {
            "shell_probe": evidence[names[1]],
            "exec_probe": evidence[names[2]],
            "fixed_database_query": docker(
                "exec", names[2], "psql", "-U", "postgres", "-tAc", "SELECT 1"
            ).stdout.strip(),
        }
        if args.output:
            args.output.write_text(json.dumps(result, indent=2))
        print(json.dumps(result), flush=True)
        assert result["shell_probe"]["server_exit_2"]
        assert result["exec_probe"]["probe_timeout"]
        assert not result["exec_probe"]["server_exit_2"]
        assert result["exec_probe"]["recovery_cycles"] == 0
        assert result["fixed_database_query"] == "1"
        print(
            "PASS: production exec probe times out without triggering PostgreSQL recovery.",
            flush=True,
        )
    finally:
        for name in reversed(created):
            docker("stop", "--time", "15", name, check=False)
        docker("network", "rm", network, check=False)


if __name__ == "__main__":
    main()
