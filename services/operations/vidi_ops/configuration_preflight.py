"""Validate a private candidate before touching live configuration or writers.

Raw Compose/service output stays within this bounded subprocess. Only a fixed
success marker or a fixed failure stage crosses the executor receipt boundary.
"""

import json
import os
import re
import sys
import tempfile
import uuid
from pathlib import Path

from .configuration import atomic_write, validate_changes
from .configuration_catalog import CATALOG
from .configuration_observation import read_file
from .pool_budget import bounded

SUCCESS = "candidate-configuration-valid-v1"
SERVICE_SUCCESS = "vidi-configuration-preflight-v1"
# Pin the loaded Operations installation before a later current-version switch.
# The child runs in the application directory, outside this Python package.
LIBRARY_ROOT = str(Path(__file__).resolve().parent.parent)
COMMANDS = {
    "admin": ("python", "-m", "app.configuration_preflight"),
    "core": ("/app/vidi-core", "--configuration-preflight"),
    "dns": ("/app/dns-proxy", "--configuration-preflight"),
}


def validate_candidate(adapter, candidate, changes=None):
    """None changes is syntax-only recovery; writes require service preflights."""
    original = (adapter.root / ".env").read_bytes()
    revision = adapter.revision()
    selected_file = read_file(original.decode()).get("DAY2_ENV_FILE")
    if (
        selected_file and selected_file.get("raw") not in {"", ".env"}
    ) or os.environ.get("DAY2_ENV_FILE", ".env") != ".env":
        raise ValueError(
            "A separate runtime environment file requires a reviewed configuration procedure"
        )
    with tempfile.TemporaryDirectory(
        prefix="configuration-review-", dir=adapter.state
    ) as temporary:
        path = Path(temporary) / "candidate.env"
        atomic_write(path, candidate)
        request = Path(temporary) / "request.json"
        atomic_write(request, json.dumps(changes).encode())
        code, output = adapter.runner.run(
            [
                sys.executable,
                "-m",
                "vidi_ops.configuration_preflight",
                str(path),
                str(request),
            ],
            timeout=240,
            stdout_only=True,
            env=dict(os.environ, PYTHONPATH=LIBRARY_ROOT, PYTHONSAFEPATH="1"),
        )
    if code or output.strip() != SUCCESS:
        stage = output.strip()
        suffix = (
            f" ({stage})"
            if stage in {"compose", "dependencies", "images", *COMMANDS}
            else ""
        )
        raise ValueError(
            "Candidate configuration preflight failed" + suffix + "; live file retained"
        )
    if original != (adapter.root / ".env").read_bytes() or revision != adapter.revision():
        raise ValueError("Runtime configuration changed during candidate validation")


def validate_resolved(config, changes):
    services = config["services"]
    for key, value in validate_changes(changes).items():
        for owner in CATALOG[key].owners:
            if services[owner].get("environment", {}).get(key) != value:
                raise ValueError("Compose overrides a requested value")
    # Admin derives Istanbul for TR and Core's school clock defaults to Istanbul.
    # A matching timezone prevents a silent cross-service disagreement.
    admin = services["admin"].get("environment", {})
    core = services["core"].get("environment", {})
    zone = admin.get("SCHOOL_TIMEZONE") or (
        "Europe/Istanbul" if admin.get("EXPECTED_COUNTRY", "TR") == "TR" else ""
    )
    if not zone or zone != (core.get("SCHOOL_TIMEZONE") or "Europe/Istanbul"):
        raise ValueError("Admin and Core school timezones must match")
    for service in COMMANDS:
        if services[service].get("entrypoint") or services[service].get("command"):
            raise ValueError("Custom service commands require a reviewed procedure")


def remove_probe(name, identity, env):
    try:
        observed = (
            bounded(
                [
                    "docker",
                    "inspect",
                    "--type",
                    "container",
                    "--format",
                    '{{.Id}} {{index .Config.Labels "io.vidi.configuration-probe"}}',
                    name,
                ],
                env=env,
                timeout=5,
                limit=256,
            )
            .strip()
            .split()
        )
        if (
            len(observed) == 2
            and re.fullmatch(r"[a-f0-9]{64}", observed[0])
            and observed[1] == identity
        ):
            bounded(
                ["docker", "rm", "--force", observed[0]],
                env=env,
                timeout=10,
                limit=1024,
            )
    except (OSError, ValueError):
        # --rm removes normally completed checks. An unavailable daemon cannot
        # justify touching other containers; labels retain orphan provenance.
        pass


def probe(candidate, changes):
    env = dict(os.environ, DAY2_ENV_FILE=str(candidate))
    compose = [
        "docker",
        "compose",
        "--env-file",
        str(candidate),
        "--env-file",
        ".deploy/image-tag.env",
        "-f",
        "docker-compose.yml",
    ]
    stage = "compose"
    try:
        config = json.loads(bounded(compose + ["config", "--format", "json"], env=env))
        if changes is None:
            return SUCCESS
        stage = "dependencies"
        validate_resolved(config, changes)
        stage = "images"
        overrides = {"services": {}}
        for service, command in COMMANDS.items():
            reference = config["services"][service]["image"]
            image = (
                bounded(
                    [
                        "docker",
                        "image",
                        "inspect",
                        "--format",
                        '{{.Id}} {{index .Config.Labels "io.vidi.configuration-preflight"}}',
                        reference,
                    ],
                    env=env,
                    timeout=10,
                    limit=256,
                )
                .strip()
                .split()
            )
            if (
                len(image) != 2
                or not re.fullmatch(r"sha256:[a-f0-9]{64}", image[0])
                or image[1] != "v1"
            ):
                raise ValueError("Active image lacks worker-free preflight support")
            overrides["services"][service] = {
                "image": image[0],
                "logging": {"driver": "none"},
                "entrypoint": [command[0]],
            }
        override = candidate.parent / "images.json"
        atomic_write(override, json.dumps(overrides).encode())
        for service, command in COMMANDS.items():
            stage = service
            identity = uuid.uuid4().hex
            name = "vidi-config-probe-" + identity
            try:
                output = bounded(
                    compose
                    + [
                        "-f",
                        str(override),
                        "run",
                        "--rm",
                        "--no-deps",
                        "--pull",
                        "never",
                        "-T",
                        "--name",
                        name,
                        "--label",
                        "io.vidi.configuration-probe=" + identity,
                        service,
                        *command[1:],
                    ],
                    env=env,
                    timeout=30,
                    limit=4096,
                )
                if output.strip() != SERVICE_SUCCESS:
                    raise ValueError("Unrecognized preflight result")
            finally:
                remove_probe(name, identity, env)
        return SUCCESS
    except Exception:  # noqa: BLE001 -- CLI boundary must withhold raw exceptions.
        return stage


def main():
    result = "compose"
    try:
        candidate, request = map(Path, sys.argv[1:])
        changes = json.loads(request.read_text())
        result = probe(candidate, changes)
    except Exception:  # noqa: BLE001 -- CLI boundary must withhold raw exceptions.
        result = "compose"
    print(result)
    return 0 if result == SUCCESS else 1


if __name__ == "__main__":
    sys.exit(main())
