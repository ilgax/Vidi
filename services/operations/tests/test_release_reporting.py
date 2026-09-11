import json
from contextlib import nullcontext

import pytest
from vidi_ops import release_reporting as reporting
from vidi_ops.observations import clean_observation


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
