import json
import os
import re
import uuid
from pathlib import Path

import httpx
import pytest
from fastapi.testclient import TestClient
from vidi_ops import management_configuration as inputs
from vidi_ops.contracts import canonical, sanitize, validate
from vidi_ops.executor import Adapter, Executor
from vidi_ops.server import create_app
from vidi_ops.store import Store

ROOT = Path(__file__).resolve().parents[3]


def indexed(snapshot):
    return {row["key"]: row for row in snapshot["inputs"]}


def test_manager_inventory_uses_loaded_values_without_production_or_step_up(tmp_path):
    source = tmp_path / "management.env"
    source.write_text(
        "OPS_ORIGIN=https://saved.example.test\nOPS_DATABASE=/private/metadata\nUNLISTED=private-canary\n"
    )
    app = create_app(
        Store(tmp_path / "ops.sqlite"), "https://ops.example.test", config_file=source
    )
    app.state.auth.bootstrap("dev", "correct-horse-battery-staple")
    with TestClient(
        app,
        base_url="https://ops.example.test",
        headers={"Origin": "https://ops.example.test"},
    ) as client:
        assert client.get("/ops/api/configuration").status_code == 403
        assert (
            client.post(
                "/ops/api/login",
                json={"name": "dev", "password": "correct-horse-battery-staple"},
            ).status_code
            == 200
        )
        data = client.get("/ops/api/configuration").json()
        rows = indexed(data)
        assert rows["OPS_ORIGIN"]["comparison"] == "different"
        assert rows["OPS_ORIGIN"]["loaded"]["value"] == "https://ops.example.test"
        assert rows["OPS_DATABASE"]["loaded"] == {"status": "present"}
        assert rows["OPS_DATABASE"]["comparison"] == "different"
        assert rows["PUBLIC_PROBES"]["loaded"]["value"] == "0"
        assert rows["PUBLIC_PROBES"]["saved"]["value"] == "0"
        assert rows["OUTAGE_WEBHOOK"]["loaded"] == {"status": "absent"}
        assert data["unrecognized_count"] == 1
        assert data["assets"][0]["status"] == "present"
        assert all(
            value not in canonical(data)
            for value in (
                "private-canary",
                "/private/metadata",
                str(tmp_path),
                "UNLISTED",
            )
        )
        source.write_text("OPS_ORIGIN=${PRIVATE}\n")
        refreshed = indexed(client.get("/ops/api/configuration").json())
        assert refreshed["OPS_ORIGIN"]["saved"]["status"] == "unresolved"
        assert refreshed["OPS_ORIGIN"]["loaded"]["value"] == "https://ops.example.test"
        client.post("/ops/api/logout")
        assert client.get("/ops/api/configuration").status_code == 403


@pytest.mark.parametrize("role", ["production", "verifier"])
def test_executor_reports_actual_loaded_identity_and_never_reads_back_tokens(
    tmp_path, monkeypatch, role
):
    source = tmp_path / "executor.json"
    token = uuid.uuid4().hex
    identity = str(uuid.uuid4())
    config = {
        "origin": "https://ops.example.test",
        "host_id": identity,
        "token": token,
        "role": role,
        "root": str(tmp_path),
        "state": str(tmp_path / "state"),
    }
    source.write_text(json.dumps(config))
    adapter = Adapter(tmp_path, role, tmp_path / "state")
    adapter.input_file = source
    executor = Executor(
        adapter,
        config["origin"],
        identity,
        token,
        transport=httpx.MockTransport(lambda _: httpx.Response(200, json={})),
    )
    monkeypatch.setattr(inputs, "VERIFIER_FILE", tmp_path / "missing.env")
    monkeypatch.setattr(inputs, "VERIFIER_ASSETS", {})
    try:
        assert "operations_configuration" in adapter.capabilities()
        source.write_text(
            json.dumps(
                {
                    **config,
                    "origin": "https://next.example.test",
                    "token": uuid.uuid4().hex,
                }
            )
        )
        data = adapter.execute("operations_configuration", {}, None)["data"]
        rows = indexed(data)
        assert rows["origin"]["comparison"] == "different"
        assert rows["origin"]["loaded"]["value"] == config["origin"]
        assert (
            rows["token"]["saved"] == rows["token"]["loaded"] == {"status": "present"}
        )
        assert rows["token"]["comparison"] == "unknown"
        assert token not in canonical(data) and str(tmp_path) not in canonical(data)
        assert validate("operations_configuration", {}, role) == {}
        with pytest.raises(ValueError):
            validate("operations_configuration", {"path": "/arbitrary"}, role)
    finally:
        executor.client.close()


def test_verifier_inventory_covers_saved_values_without_claiming_job_consumption(
    tmp_path, monkeypatch
):
    source = tmp_path / "verifier.env"
    source.write_text(
        "R2_BUCKET_NAME=backups\nR2_SECRET_ACCESS_KEY=private-canary\nR2_ACCESS_KEY_ID=private-other\nR2_ENDPOINT=https://example.test?credential=private-canary\nBACKUP_R2_PREFIX=/private/prefix\nBACKUP_VERIFY_PING_URL=private-webhook\nUNKNOWN=private-value\n"
    )
    identity = tmp_path / "age.identity"
    identity.write_text("private-age-canary")
    monkeypatch.setattr(inputs, "VERIFIER_FILE", source)
    monkeypatch.setattr(
        inputs, "VERIFIER_ASSETS", {"backup_decryption_identity": identity}
    )
    data = inputs.executor(Adapter(tmp_path, "verifier", tmp_path / "state"))
    rows = indexed(data)
    assert rows["R2_BUCKET_NAME"]["saved"]["value"] == "backups"
    assert rows["R2_ENDPOINT"]["saved"] == {"status": "invalid"}
    assert all(
        row["loaded"]["status"] == "unobserved"
        for row in data["inputs"]
        if row["owner"] != "executor"
    )
    assert data["assets"][0]["status"] == "present"
    assert data["unrecognized_count"] == 1
    persisted = indexed(sanitize(data))
    assert persisted["R2_SECRET_ACCESS_KEY"]["type"] == "protected"
    assert persisted["R2_SECRET_ACCESS_KEY"]["workflow"] == "deferred"
    assert "[redacted" not in canonical(sanitize(data))
    assert all(
        value not in canonical(data) for value in ("private", str(tmp_path), "UNKNOWN")
    )


@pytest.mark.parametrize(
    "content",
    [
        '{"origin":"https://a.test","origin":"https://b.test"}',
        '{"token":' + "[]" * 100,
        "x" * (inputs.LIMIT + 1),
    ],
    ids=["duplicate", "malformed", "oversized"],
)
def test_malformed_duplicate_and_oversized_files_do_not_expose_partial_values(
    tmp_path, content
):
    source = tmp_path / "config.json"
    source.write_text(content)
    assert inputs.saved_file(source, json_file=True) == ({"status": "unavailable"}, {})


@pytest.mark.skipif(os.name != "posix", reason="Native no-follow and FIFO behavior")
def test_symlinks_and_nonregular_files_are_not_opened(tmp_path):
    source = tmp_path / "secret"
    source.write_text("hidden-canary")
    link = tmp_path / "link"
    link.symlink_to(source)
    fifo = tmp_path / "pipe"
    os.mkfifo(fifo)
    for path in (link, fifo, tmp_path):
        assert inputs.saved_file(path) == ({"status": "unsupported"}, {})


def test_inventory_covers_shipped_management_executor_and_verifier_inputs():
    def dotenv_keys(path):
        return set(re.findall(r"^([A-Z][A-Z0-9_]+)=", path.read_text(), re.MULTILINE))

    assert dotenv_keys(ROOT / "docs/operations.env.example") == inputs.MANAGER.keys()
    assert (
        json.loads((ROOT / "docs/operations-executor.json.example").read_text()).keys()
        == inputs.EXECUTOR.keys()
    )
    assert (
        dotenv_keys(ROOT / "docs/backup-verifier.env.example") == inputs.VERIFIER.keys()
    )
    service_keys = set(
        re.findall(
            r"\$\{((?:BACKUP_VERIFY|VIDI_DEPLOYMENT)_[A-Z_]+)",
            (ROOT / "deploy/verify-backup.sh").read_text(),
        )
    )
    compose_keys = set(
        re.findall(
            r"\$\{([A-Z][A-Z0-9_]+)",
            (ROOT / "deploy/backup-verifier.compose.yml").read_text(),
        )
    )
    assert (
        service_keys | compose_keys
        <= inputs.VERIFIER_SERVICE.keys() | inputs.VERIFIER_IMAGE.keys()
    )
