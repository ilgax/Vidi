import json
import sqlite3
import time
from contextlib import nullcontext

import httpx
import pytest
from vidi_ops.configuration import atomic_write, inventory, stage, validate_changes
from vidi_ops.contracts import RESULT_LIMIT, canonical, digest
from vidi_ops.executor import Adapter, Executor


def test_excluded_host_controls_never_reach_commands(tmp_path):
    class NoCommands:
        def run(self, *args, **kwargs):
            pytest.fail("An excluded action reached the command runner")

    with pytest.raises(ValueError, match="role"):
        Adapter(tmp_path, "runner", tmp_path / "runner-state")
    adapter = Adapter(tmp_path, "production", tmp_path / "state", NoCommands())
    for action in ("sync_certificates", "renew_certificates", "runner_maintenance"):
        with pytest.raises(ValueError):
            adapter.execute(action, {}, None)


def test_configuration_never_returns_secrets_and_rejects_code(tmp_path):
    path = tmp_path / ".env"
    path.write_text("SECRET_KEY=private-test-value\nADMIN_DB_POOL_SIZE=5\n")
    assert "private-test-value" not in canonical(inventory(path))
    assert inventory(path)["other_settings"][0] == {
        "key": "SECRET_KEY",
        "configured": True,
        "editable": False,
    }
    for changes in (
        {"SECRET_KEY": "abc"},
        {"ADMIN_DB_POOL_SIZE": "99"},
        {"SCHOOL_TIMEZONE": "$(echo x)"},
        {"SCHOOL_TIMEZONE": "Fake/Zone"},
    ):
        with pytest.raises(ValueError):
            validate_changes(changes)
    previous, candidate = stage(path, {"ADMIN_DB_POOL_SIZE": "6"})
    atomic_write(path, candidate)
    assert inventory(path)["settings"][0]["value"] == "6"
    atomic_write(path, previous)
    assert inventory(path)["settings"][0]["value"] == "5"


def test_image_tag_uses_actual_deployed_marker_contract(tmp_path):
    (tmp_path / ".deploy").mkdir()
    marker = tmp_path / ".deploy/image-tag.env"
    marker.write_text("VIDI_IMAGE_TAG=1.4.2\n")
    adapter = Adapter(tmp_path, "production", tmp_path / "state")
    assert adapter.compose("ps")[-1] == "ps"
    marker.write_text("VIDI_IMAGE_TAG=latest\n")
    with pytest.raises(ValueError):
        adapter.compose("ps")


@pytest.mark.parametrize("oversized", [False, True])
def test_executor_resends_completed_receipt_without_running_twice(tmp_path, oversized):
    calls, results = [], []

    class FakeAdapter:
        state = tmp_path
        role = "production"

        def diagnostics(self):
            return {}

        def revision(self):
            return "revision"

        def capabilities(self):
            return ["diagnostics"]

        def execute(self, *args):
            calls.append(args)
            return {
                "data": {"healthy": True, "output": "処" * 30000 if oversized else ""}
            }

    operation = {
        "id": "op-1",
        "host": "host-1",
        "action": "diagnostics",
        "arguments": "{}",
        "expected_revision": None,
        "fingerprint": digest(["host-1", "diagnostics", {}, None]),
        "created": time.time(),
        "expires": time.time() + 300,
        "receipt": "receipt-1",
    }

    def transport(request):
        assert request.headers["Authorization"].startswith("Bearer ")
        if request.url.path.endswith("/claim"):
            return httpx.Response(200, json={"operation": operation})
        if "/operations/" in request.url.path:
            results.append(json.loads(request.content))
        return httpx.Response(200, json={"ok": True})

    executor = Executor(
        FakeAdapter(),
        "https://ops.example.test",
        "host-1",
        "a" * 48,
        httpx.MockTransport(transport),
    )
    executor.once()
    executor.once()
    assert len(calls) == 1
    expected_status = "unknown" if oversized else "succeeded"
    assert [result["status"] for result in results] == [expected_status] * 2
    assert all(len(canonical(result["result"])) <= RESULT_LIMIT for result in results)
    # A receipt from an older executor must also become deliverable without rerun.
    with sqlite3.connect(executor.ledger) as connection:
        connection.execute(
            "UPDATE receipts SET status='succeeded',result=?",
            (canonical({"output": "処" * 30000}),),
        )
    executor.once()
    assert len(calls) == 1 and results[-1]["status"] == "unknown"
    assert results[-1]["result"]["result_omitted"] is True
    with sqlite3.connect(executor.ledger) as connection:
        connection.execute("UPDATE receipts SET status='running'")
    executor.once()
    assert len(calls) == 1 and results[-1]["status"] == "unknown"


def test_executor_rejects_http_redirect_origins_and_embedded_credentials(tmp_path):
    adapter = Adapter(tmp_path, "production", tmp_path / "state")
    for url in (
        "http://ops.test",
        "https://a:b@ops.test",
        "https://ops.test/path",
        "https://ops.test?token=x",
    ):
        with pytest.raises(ValueError):
            Executor(adapter, url, "host-1", "a" * 48)


def test_interrupted_configuration_apply_has_an_explicit_validated_recovery(tmp_path):
    (tmp_path / ".deploy").mkdir()
    (tmp_path / ".deploy/active-release").write_text("v1.4.2")
    (tmp_path / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2")
    (tmp_path / "deploy/production").mkdir(parents=True)
    (tmp_path / "deploy/production/deploy.sh").write_text("# fixture")
    (tmp_path / "deploy/operations-lock.sh").write_text("# fixture")
    environment = tmp_path / ".env"
    original = b"ACCESS_TOKEN_EXPIRE_MINUTES=5\nSECRET_KEY=private-fixture\n"
    environment.write_bytes(original)
    commands, failure = [], [True]

    class FakeRunner:
        def run(self, arguments, **_kwargs):
            commands.append(arguments)
            if "vidi_ops.configuration_preflight" in arguments:
                return 0, "candidate-configuration-valid-v1"
            if arguments[0] == "bash" and failure[0]:
                raise OSError("simulated interruption")
            return 0, "healthy"

    adapter = Adapter(tmp_path, "production", tmp_path / "state", FakeRunner())
    adapter.lock = lambda: nullcontext(8)
    revision = adapter.revision()
    with pytest.raises(ValueError, match="changed"):
        adapter.execute(
            "apply_configuration",
            {"changes": {"ACCESS_TOKEN_EXPIRE_MINUTES": "20160"}},
            "stale-revision",
        )
    assert environment.read_bytes() == original and not commands
    with pytest.raises(OSError):
        adapter.execute(
            "apply_configuration",
            {"changes": {"ACCESS_TOKEN_EXPIRE_MINUTES": "20160"}},
            revision,
        )
    assert b"ACCESS_TOKEN_EXPIRE_MINUTES=20160" in environment.read_bytes()
    assert (adapter.state / "previous.env").read_bytes() == original
    assert "restore_configuration" in adapter.capabilities()
    failure[0] = False
    result = adapter.execute("restore_configuration", {}, adapter.revision())
    assert result["exit_code"] == 0 and environment.read_bytes() == original
    assert commands[-2][2] == "vidi_ops.configuration_preflight"
    assert commands[-1] == ["bash", "deploy/production/deploy.sh", "v1.4.2"]
