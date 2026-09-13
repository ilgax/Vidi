import json

import pytest
from vidi_ops.backup_reporting import Receipt, read_verification
from vidi_ops.monitor import Monitor
from vidi_ops.store import Store
from vidi_ops.vault import Vault


def successful_receipt():
    return {
        "status": "succeeded",
        "stage": "complete",
        "started_at": 100,
        "completed_at": 200,
        "exit_code": 0,
        "report": {
            "snapshot_key": "rolling/2026/09/vidi-test-sha256_" + "a" * 64 + ".tar.age",
            "snapshot_created_at": "2026-09-11T00:00:00Z",
            "release": "v1.4.2",
            "schema": {"alembic": "f5b6c7d8e9a0", "nanomdm": "1"},
            "database_checks": "passed",
        },
    }


def test_verifier_preserves_success_separately_and_rejects_raw_output(tmp_path):
    assert not read_verification(tmp_path)["available"]
    success = successful_receipt()
    (tmp_path / "last-success.json").write_text(json.dumps(success))
    failed = {
        **success,
        "status": "failed",
        "exit_code": 1,
        "stage": "pull",
        "report": None,
    }
    latest = tmp_path / "latest.json"
    latest.write_text(json.dumps(failed))
    observed = read_verification(tmp_path)
    assert observed["available"]
    assert observed["latest"]["status"] == "failed"
    assert (
        observed["last_success"]["report"]["snapshot_key"]
        == success["report"]["snapshot_key"]
    )
    latest.write_text(json.dumps({**failed, "output": "password=private"}))
    assert read_verification(tmp_path) == {
        "available": False,
        "latest": None,
        "last_success": None,
    }
    latest.write_text("x" * 20000)
    assert not read_verification(tmp_path)["available"]


@pytest.mark.parametrize(
    "change",
    [
        {"report": None},
        {"completed_at": None},
        {"completed_at": 99},
        {"exit_code": 1},
        {"stage": "pull"},
    ],
)
def test_verifier_cannot_claim_success_without_completed_evidence(change):
    with pytest.raises(ValueError):
        Receipt.model_validate({**successful_receipt(), **change})


def test_monitor_detects_missing_failed_interrupted_and_overdue_verification(tmp_path):
    clock = [1000000.0]
    store = Store(tmp_path / "ops.sqlite", clock=lambda: clock[0])
    host = store.register_host("dev", "Verifier", "verifier")
    monitor = Monitor(store, Vault(store))
    success = successful_receipt()
    success.update(started_at=999000, completed_at=999100)

    def observe(verification):
        store.observe(
            host["id"],
            "revision",
            {"observed_at": clock[0], "backup_verification": verification},
            [],
        )
        monitor.once()
        return monitor.status()[0]["details"]["issues"]

    assert "backup_verification_unavailable" in observe({"available": False})
    assert not observe({"available": True, "latest": success, "last_success": success})
    failed = {
        **success,
        "status": "failed",
        "stage": "pull",
        "report": None,
        "exit_code": 1,
    }
    assert "backup_verification_failed" in observe(
        {"available": True, "latest": failed, "last_success": success}
    )
    running = {
        **failed,
        "status": "running",
        "started_at": 900000,
        "completed_at": None,
    }
    assert "backup_verification_interrupted" in observe(
        {"available": True, "latest": running, "last_success": success}
    )
    clock[0] += 9 * 86400
    assert "backup_verification_stale" in observe(
        {"available": True, "latest": success, "last_success": success}
    )
    monitor.close()
