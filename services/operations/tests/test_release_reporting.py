import json
from contextlib import nullcontext

import pytest
from fastapi.testclient import TestClient
from vidi_ops import release_reporting as reporting
from vidi_ops.observations import clean_observation
from vidi_ops.server import create_app
from vidi_ops.store import Store


@pytest.fixture
def state(tmp_path, monkeypatch):
    path = tmp_path / ".deploy"
    path.mkdir()
    (path / "active-release").write_text("v1.4.2")
    monkeypatch.setattr(reporting, "observation_lock", lambda _: nullcontext(True))
    monkeypatch.setattr(
        reporting,
        "bundle",
        lambda _state, name: reporting.Bundle(
            identity="a" * 64 if name == "current-bundle" else "bootstrap-" + "b" * 64,
            release="v1.4.2" if name == "current-bundle" else "v1.4.1",
            commit="c" * 40,
        ),
    )
    return path


def attempt(**changes):
    return dict(
        release="v1.4.2",
        commit="c" * 40,
        bundle="a" * 64,
        previous_release="v1.4.1",
        started_at=100.0,
        status="succeeded",
        finished_at=110.0,
        exit_code=0,
        active_bundle="a" * 64,
        **changes,
    )


def test_interrupted_attempt_and_last_success_are_independent(state, monkeypatch):
    good = attempt()
    (state / "bundle-last-success.json").write_text(json.dumps(good))
    pending = {**good, "status": "deploying", "started_at": 120.0}
    for key in ("finished_at", "exit_code", "active_bundle"):
        pending.pop(key)
    (state / "bundle-attempt.json").write_text(json.dumps(pending))
    report = reporting.read_releases(state.parent)
    assert report["state"] == "interrupted"
    assert report["latest"]["status"] == "deploying"
    assert report["last_success"]["status"] == "succeeded"
    (state / "recovery-required").write_text("v1.4.2")
    assert reporting.read_releases(state.parent)["state"] == "recovery_required"
    monkeypatch.setattr(reporting, "observation_lock", lambda _: nullcontext(False))
    assert reporting.read_releases(state.parent) == {
        "available": True,
        "state": "running",
    }


def test_missing_lock_and_mismatched_release_never_appear_healthy(state, monkeypatch):
    (state / "active-release").write_text("v1.4.1")
    assert reporting.read_releases(state.parent)["state"] == "inconsistent"

    def unavailable(_):
        raise OSError("No lock observation")

    monkeypatch.setattr(reporting, "observation_lock", unavailable)
    assert reporting.read_releases(state.parent) == {
        "available": False,
        "state": "unavailable",
    }


def test_invalid_private_and_oversized_receipts_fail_closed(state):
    path = state / "bundle-attempt.json"
    for value in (
        {**attempt(), "password": "private"},
        {**attempt(), "exit_code": 1},
        {**attempt(), "bundle": "../../private"},
        {**attempt(), "finished_at": 99.0},
    ):
        path.write_text(json.dumps(value))
        assert reporting.read_releases(state.parent)["available"] is False
    path.write_text("x" * 16385)
    assert reporting.read_releases(state.parent)["available"] is False


def test_bounded_ordered_history_and_public_identities_survive_cleaning(state):
    history = state / "bundle-history"
    history.mkdir()
    for number in range(25):
        (history / f"{number}.json").write_text(
            json.dumps({**attempt(), "started_at": float(number)})
        )
    releases = reporting.read_releases(state.parent)
    assert len(releases["history"]) == 20
    assert releases["history"][0]["started_at"] == 24
    result = clean_observation(
        {
            "executor_version": "1",
            "observed_at": 120.0,
            "disk": {"total": 100, "free": 50, "used": 50},
            "releases": releases,
        }
    )
    assert result["releases"]["previous"]["identity"] == "bootstrap-" + "b" * 64
    assert result["releases"]["current"]["commit"] == "c" * 40


def test_backup_must_belong_to_the_same_attempt():
    backup = {
        "format": 1,
        "snapshot_key": "rolling/2026/09/vidi-test-sha256_" + "a" * 64 + ".tar.age",
        "snapshot_created_at": "2026-09-11T00:00:00Z",
        "completed_at": 105,
        "release": "v1.4.1",
        "schema": {"alembic": "oldrev", "nanomdm": "1"},
        "physical_backup_checks": "passed",
        "ciphertext_checks": "passed",
        "signature_checks": "passed",
    }
    assert reporting.Attempt.model_validate({**attempt(), "backup": backup}).backup
    for changes in (
        {"release": "v1.4.0"},
        {"completed_at": 50},
        {"snapshot_key": "private"},
    ):
        with pytest.raises(ValueError):
            reporting.Attempt.model_validate(
                {**attempt(), "backup": {**backup, **changes}}
            )


@pytest.mark.parametrize("commit", [None, "c" * 40])
def test_first_install_report_reaches_manager_without_previous_release(
    state, monkeypatch, commit
):
    previous = reporting.Bundle(identity="bootstrap-" + "b" * 64)
    current = reporting.Bundle(identity="a" * 64, release="v1.4.2", commit=commit)
    monkeypatch.setattr(
        reporting,
        "bundle",
        lambda _state, name: current if name == "current-bundle" else previous,
    )
    first = {**attempt(), "previous_release": None, "commit": commit}
    for name in ("bundle-attempt.json", "bundle-last-success.json"):
        (state / name).write_text(json.dumps(first))
    (state / "bundle-history").mkdir()
    (state / "bundle-history" / "1.json").write_text(json.dumps(first))
    releases = reporting.read_releases(state.parent)
    assert releases["state"] == "idle"
    observation = {
        "executor_version": "1",
        "observed_at": 120.0,
        "disk": {"total": 100, "free": 50, "used": 50},
        "releases": releases,
    }
    cleaned = clean_observation(observation)
    assert clean_observation(cleaned) == cleaned
    store = Store(state.parent / "ops.sqlite")
    host = store.register_host("dev", "Production", "production")
    with TestClient(create_app(store, "https://ops.example.test")) as client:
        response = client.post(
            f"/ops/api/hosts/{host['id']}/observation",
            headers={"Authorization": f"Bearer {host['token']}"},
            json={"revision": "initial", "observation": observation, "capabilities": []},
        )
    assert response.status_code == 200
    saved = store.hosts()[0]
    assert saved["online"]
    assert saved["observation"]["releases"] == releases
    for entry in (releases["latest"], releases["last_success"], *releases["history"]):
        assert entry["status"] == "succeeded" and entry.get("previous_release") is None
        assert entry["active_bundle"] == current.identity


def test_backup_with_unknown_schema_metadata_survives_release_serialization():
    backup = {
        "format": 1,
        "snapshot_key": "rolling/2026/09/vidi-test-sha256_" + "a" * 64 + ".tar.age",
        "snapshot_created_at": "2026-09-11T00:00:00Z",
        "completed_at": 105,
        "release": "v1.4.1",
        "schema": {"alembic": None, "nanomdm": None},
        "physical_backup_checks": "passed",
        "ciphertext_checks": "passed",
        "signature_checks": "passed",
    }
    receipt = reporting.Attempt.model_validate({**attempt(), "backup": backup})
    serialized = receipt.model_dump(by_alias=True, exclude_none=True)
    assert reporting.Attempt.model_validate(serialized) == receipt
    for field in ("physical_backup_checks", "ciphertext_checks", "signature_checks"):
        missing = {key: value for key, value in backup.items() if key != field}
        with pytest.raises(ValueError):
            reporting.Attempt.model_validate({**attempt(), "backup": missing})


def test_initial_recovery_backup_requires_matching_bundle_and_partial_schema_identity():
    backup = {
        "format": 1,
        "snapshot_key": "rolling/2026/09/vidi-test-sha256_" + "a" * 64 + ".tar.age",
        "snapshot_created_at": "2026-09-11T00:00:00Z",
        "completed_at": 105,
        "release": "v1.4.2",
        "schema": {"alembic": "initial-provisioning", "nanomdm": "initial-provisioning"},
        "physical_backup_checks": "passed",
        "ciphertext_checks": "passed",
        "signature_checks": "passed",
        "initial_deployment_bundle": "a" * 64,
    }
    recovery = {
        **attempt(), "kind": "reconcile", "initial_recovery": True,
        "previous_release": None, "backup": backup,
    }
    valid = reporting.Attempt.model_validate(recovery)
    assert reporting.Attempt.model_validate(valid.model_dump(by_alias=True, exclude_none=True)) == valid
    for changes in (
        {"initial_deployment_bundle": None},
        {"initial_deployment_bundle": "b" * 64},
        {"schema": {"alembic": "newrev", "nanomdm": "initial-provisioning"}},
        {"schema": {"alembic": "initial-provisioning", "nanomdm": None}},
        {"release": "v1.4.1"},
    ):
        with pytest.raises(ValueError):
            reporting.Attempt.model_validate({**recovery, "backup": {**backup, **changes}})
    missing_identity = {key: value for key, value in backup.items() if key != "initial_deployment_bundle"}
    with pytest.raises(ValueError):
        reporting.Attempt.model_validate({**recovery, "backup": missing_identity})
    with pytest.raises(ValueError):
        reporting.Attempt.model_validate({**attempt(), "backup": {**backup, "release": "v1.4.1"}})
