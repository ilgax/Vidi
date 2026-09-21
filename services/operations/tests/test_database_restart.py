"""Restart boundaries and durable recovery share the real host controller."""

import pytest
from test_maintenance import IDENTITY
from test_maintenance import host as host  # noqa: PLC0414 - shared pytest fixture
from vidi_ops.contracts import validate


def restart(host):
    adapter, worker, *_ = host
    return worker.execute(
        "restart_database", {"maintenance_id": IDENTITY}, adapter.revision()
    )


def calls(runner, token):
    return [command for command, _ in runner.calls if token in command]


def test_restart_keeps_boot_and_container_and_replay_does_not_stop_again(host):
    adapter, worker, runner, system, *_ = host
    revision, boot = adapter.revision(), system.boot
    result = restart(host)
    receipt = worker.read()
    assert receipt["stage"] == "ready" and receipt["backup"]
    assert result["data"]["maintenance"]["kind"] == "database_restart"
    assert result["data"]["maintenance"]["database_restart_confirmed"] is True
    assert not result["data"]["maintenance"]["reboot_confirmed"]
    assert system.boot == boot and not calls(runner, "reboot")
    stops = calls(runner, "stop")
    assert [command[-1] for command in stops] == ["proxy", "relay", "postgres"]
    assert "deploy/relay.compose.yml" in stops[1]
    assert calls(runner, "start") == [
        ["docker", "start", receipt["containers"]["postgres"]["id"]]
    ]
    assert all(row["running"] for row in runner.containers.values())
    count = len(runner.calls)
    assert worker.can_continue(
        "restart_database", {"maintenance_id": IDENTITY}, revision
    )
    worker.execute("restart_database", {"maintenance_id": IDENTITY}, revision)
    assert not any(
        "stop" in command or "start" in command for command, _ in runner.calls[count:]
    )
    assert not worker.owner.exists()


@pytest.mark.parametrize("boundary", ["before_start", "after_start"])
def test_lost_ack_retries_start_without_stopping_again(host, monkeypatch, boundary):
    adapter, worker, runner, *_ = host
    original, revision = runner.run, adapter.revision()

    def crash(command, **kwargs):
        if command[:2] == ["docker", "start"]:
            assert worker.read()["stage"] == "restoring"
            if boundary == "after_start":
                original(command, **kwargs)
            raise SystemExit("Lost executor before recording startup")
        return original(command, **kwargs)

    monkeypatch.setattr(runner, "run", crash)
    with pytest.raises(SystemExit):
        restart(host)
    assert worker.owner.exists()
    stopped = calls(runner, "stop")
    monkeypatch.setattr(runner, "run", original)
    result = worker.execute("restart_database", {"maintenance_id": IDENTITY}, revision)
    assert result["data"]["maintenance"]["database_restart_confirmed"]
    assert calls(runner, "stop") == stopped


def test_failed_backup_can_recover_without_claiming_restart(host):
    adapter, worker, runner, *_ = host
    runner.backup_failure = True
    with pytest.raises(ValueError, match="requires recovery"):
        restart(host)
    assert not calls(runner, "stop")
    result = worker.execute(
        "resume_host_maintenance", {"maintenance_id": IDENTITY}, adapter.revision()
    )
    assert result["data"]["maintenance"]["stage"] == "ready"
    assert not result["data"]["maintenance"]["database_restart_confirmed"]
    assert not calls(runner, "stop")


def test_successful_stop_command_cannot_hide_running_writer(host, monkeypatch):
    _adapter, worker, runner, *_ = host
    original = runner.run

    def still_running(command, **kwargs):
        result = original(command, **kwargs)
        if "stop" in command and command[-1] == "proxy":
            runner.containers["core"]["running"] = True
        return result

    monkeypatch.setattr(runner, "run", still_running)
    with pytest.raises(ValueError, match="requires recovery"):
        restart(host)
    assert worker.read()["stage"] == "recovery_required"
    assert runner.containers["postgres"]["running"]
    assert not any(command[-1] == "postgres" for command in calls(runner, "stop"))


@pytest.mark.parametrize(
    "failure", ["unchanged_process", "missing_evidence", "recovery", "unhealthy"]
)
def test_restart_needs_positive_new_database_evidence_before_writers(
    host, monkeypatch, failure
):
    _adapter, worker, runner, *_ = host
    original = runner.run

    def broken(command, **kwargs):
        if command[:2] == ["docker", "start"]:
            result = original(command, **kwargs)
            if failure == "unchanged_process":
                runner.postgres_started -= 1
            if failure == "unhealthy":
                runner.postgres_health = "unhealthy"
            return result
        if command[-1].startswith("SELECT json_build_object('started'") and calls(
            runner, "start"
        ):
            if failure == "missing_evidence":
                return 1, "private database output"
            if failure == "recovery":
                return 0, '{"started":"1700000000000001","recovery":true}'
        return original(command, **kwargs)

    monkeypatch.setattr(runner, "run", broken)
    with pytest.raises(ValueError, match="requires recovery"):
        restart(host)
    assert worker.read()["stage"] == "recovery_required"
    assert not calls(runner, "reconcile")
    assert not runner.containers["core"]["running"]
    assert "private" not in worker.path.read_text()


def test_restart_contract_is_production_only_and_rejects_freeform_commands():
    args = {"maintenance_id": IDENTITY}
    assert validate("restart_database", args, "production") == args
    for values, role in [
        (args, "verifier"),
        ({**args, "sql": "SELECT 1"}, "production"),
        ({}, "production"),
    ]:
        with pytest.raises(ValueError):
            validate("restart_database", values, role)
