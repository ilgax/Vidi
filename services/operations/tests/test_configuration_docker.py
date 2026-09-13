"""Opt-in acceptance against Docker; uses only labelled disposable fixtures."""

import json
import os
import subprocess
import uuid

import pytest
from vidi_ops.configuration import inventory
from vidi_ops.configuration_observation import observe_containers, parse_inspection
from vidi_ops.contracts import canonical, sanitize
from vidi_ops.executor import Runner


@pytest.mark.skipif(
    os.environ.get("VIDI_TEST_DOCKER_INVENTORY") != "1",
    reason="Opt in to disposable Docker acceptance",
)
def test_actual_docker_projection_excludes_secret_values_and_host_paths(tmp_path):
    project = "vidi-ops-inventory-" + uuid.uuid4().hex
    secret = "private-fixture-canary-" + "x" * 8000
    environment = tmp_path / ".env"
    environment.write_text(
        f"SECRET_KEY={secret}\nFCM_CREDENTIALS_JSON={secret}\n"
        "CORE_DB_MAX_CONNS=12\nADMIN_DB_POOL_SIZE=5\n"
        "NANOMDM_API_URL=http://mdm:9000\nPLAY_INTEGRITY_REQUIRED=true\n"
        "SCHOOL_TIMEZONE=Europe/Istanbul\nUNCATALOGUED=unknown-private-canary\n",
        encoding="utf-8",
    )
    account = tmp_path / "account.json"
    account.write_text('{"private_key":"file-private-canary"}')
    running_environment = tmp_path / "running.env"
    running_environment.write_text(
        environment.read_text().replace("CORE_DB_MAX_CONNS=12", "CORE_DB_MAX_CONNS=9"),
        encoding="utf-8",
    )
    ids, captures = [], []

    def docker(*args):
        result = subprocess.run(
            ["docker", *args], check=True, capture_output=True, text=True, timeout=30
        )
        return result.stdout.strip()

    class CapturingRunner(Runner):
        def run(self, arguments, **kwargs):
            result = super().run(arguments, **kwargs)
            if arguments[:2] == ["docker", "inspect"]:
                captures.append(result[1])
            return result

    def compose(*args):
        assert args[:3] == ("ps", "--all", "--quiet")
        return [
            "docker",
            "ps",
            "--all",
            "--quiet",
            "--no-trunc",
            "--filter",
            "label=vidi.inventory-fixture=" + project,
            "--filter",
            "label=com.docker.compose.service=" + args[3],
        ]

    try:
        for service in ("core", "admin"):
            ids.append(
                docker(
                    "run",
                    "--detach",
                    "--rm",
                    "--pull=never",
                    "--network=none",
                    "--memory=32m",
                    "--cpus=0.25",
                    "--read-only",
                    "--cap-drop=ALL",
                    "--label",
                    "vidi.purpose=operations-integration",
                    "--label",
                    "vidi.inventory-fixture=" + project,
                    "--label",
                    "com.docker.compose.service=" + service,
                    "--env-file",
                    str(running_environment),
                    "--mount",
                    f"type=bind,source={account},target=/app/secrets/fcm_credentials.json,readonly",
                    "--entrypoint",
                    "sleep",
                    "vidi-operations-backup-test:local",
                    "300",
                )
            )
        observed = observe_containers(CapturingRunner(tmp_path), compose)
        # Surface projection/parser failures on synthetic data during acceptance.
        if observed["core"]["status"] == "unavailable" and len(captures) > 1:
            parse_inspection("core", captures[1])
        assert observed["core"]["status"] == "running", observed
        assert observed["admin"]["status"] == "running"
        assert observed["postgres"]["status"] == "absent"
        data = inventory(environment, observed)
        rows = {row["key"]: row for row in data["catalog"]}
        assert rows["CORE_DB_MAX_CONNS"]["running"][0]["value"] == "9"
        assert rows["CORE_DB_MAX_CONNS"]["running"][0]["comparison"] == "different"
        assert rows["SECRET_KEY"]["running"][0]["status"] == "present"
        assert all(
            mount["status"] == "mounted" for mount in data["assets"][0]["mounts"]
        )
        projected = json.dumps(captures) + canonical(sanitize(data))
        for canary in (
            "private-fixture-canary",
            "file-private-canary",
            "unknown-private-canary",
            str(account),
        ):
            assert canary not in projected
        assert len(canonical(sanitize(data))) < 131072
    finally:
        for container_id in ids:
            docker("rm", "--force", container_id)
