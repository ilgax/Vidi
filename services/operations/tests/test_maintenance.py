import importlib.util
import json
import os
import shutil
import sqlite3
import subprocess
import sys
import time
from contextlib import nullcontext
from datetime import UTC, datetime
from pathlib import Path

import httpx
import pytest
from vidi_ops import maintenance
from vidi_ops.contracts import SERVICES, canonical, digest, validate
from vidi_ops.executor import Adapter, Executor, Runner
from vidi_ops.maintenance import HostMaintenance
from vidi_ops.ubuntu_apt_guard import HELPER, UNITS, show_command

REPO = Path(__file__).resolve().parents[3]
IDENTITY = "a" * 32
BOOT = "11111111-2222-3333-4444-555555555555"
AFTER_BOOT = "66666666-2222-3333-4444-555555555555"


@pytest.fixture
def host(tmp_path, monkeypatch):
    root = tmp_path / "runtime"
    (root / ".deploy").mkdir(parents=True)
    (root / "deploy/production").mkdir(parents=True)
    for name in (
        "deploy/operations-lock.sh",
        "deploy/production/release-bundle.py",
        "deploy/run-backup.sh",
        "deploy/production/backup-receipt.py",
    ):
        shutil.copyfile(REPO / name, root / name)
    (root / ".deploy/active-release").write_text("v1.4.2")
    (root / ".deploy/image-tag.env").write_text("VIDI_IMAGE_TAG=1.4.2")
    (root / ".deploy/db-revision").write_text("schema123")
    clock = [time.time()]
    report = {"state": "idle", "current": {"identity": "b" * 64, "release": "v1.4.2"}}
    monkeypatch.setattr(maintenance, "read_releases", lambda _: report)

    class System:
        boot = BOOT

        def info(self):
            return {
                "supported": True,
                "os": "Ubuntu 24.04",
                "boot_id": self.boot,
                "reboot_required": True,
            }

    class Commands:
        def __init__(self):
            self.calls = []
            self.backup_failure = self.stop_failure = self.reconcile_failure = False
            self.crash_reboot = False
            self.backup_override = None
            self.jobs = ""
            self.native_updates = "ready"
            self.postgres_health = "healthy"
            self.postgres_started = 1700000000000000
            self.containers = {
                service: {
                    "id": f"{i + 1:x}" * 64,
                    "image": "sha256:" + "c" * 64,
                    "restart": "unless-stopped",
                    "running": True,
                    "exit_code": 0,
                    "oom_killed": False,
                }
                for i, service in enumerate(SERVICES)
            }

        def run(self, command, **kwargs):
            self.calls.append((command, kwargs))
            if command[-1].startswith("SELECT json_build_object('started'"):
                return 0, canonical({"started": str(self.postgres_started), "recovery": False})
            if command[0] == "/usr/bin/python3" and command[1].endswith(
                "ubuntu_apt_guard.py"
            ):
                assert command[2] == "policy" and kwargs["stdout_only"]
                return 0, '{"safe":true}'
            if command == show_command():
                if self.native_updates == "unavailable":
                    return 1, "private native output"
                state = "inactive" if self.native_updates == "ready" else "activating"
                return 0, "\n\n".join(
                    f"Id={unit}\nLoadState=loaded\nActiveState={state}\nNeedDaemonReload=no\n"
                    f"ExecStart={{ path=/usr/bin/python3 ; argv[]=/usr/bin/python3 {HELPER} {action} ; ignore_errors=no ; }}"
                    for unit, action in UNITS.items()
                )
            if command[:2] == ["systemctl", "is-enabled"]:
                return 0, "enabled\nenabled"
            if command[-1] == "maintenance":
                assert kwargs["stdout_only"] and kwargs["timeout"] is None
                assert kwargs["env"]["VIDI_MAINTENANCE_ID"] == IDENTITY
                stamp = datetime.fromtimestamp(clock[0], UTC).strftime(
                    "%Y-%m-%dT%H:%M:%SZ"
                )
                backup = {
                    "format": 1,
                    "snapshot_key": f"rolling/{stamp[:4]}/{stamp[5:7]}/vidi-test-sha256_{'d' * 64}.tar.age",
                    "snapshot_created_at": stamp,
                    "completed_at": int(clock[0]),
                    "release": "v1.4.2",
                    "schema": {"alembic": "schema123", "nanomdm": "v1"},
                    "physical_backup_checks": "passed",
                    "ciphertext_checks": "passed",
                    "signature_checks": "passed",
                }
                return int(self.backup_failure), self.backup_override or canonical(
                    backup
                )
            if command[:2] == ["docker", "inspect"]:
                row = next(
                    row for row in self.containers.values() if row["id"] == command[-1]
                )
                if command[3] == maintenance.POSTGRES_HEALTH_FORMAT:
                    return 0, canonical(
                        {
                            "id": row["id"],
                            "image": row["image"],
                            "running": row["running"],
                            "paused": False,
                            "restarting": False,
                            "health": self.postgres_health,
                        }
                    )
                return 0, canonical(row)
            if "ps" in command:
                return (
                    (0, self.containers[command[-1]]["id"])
                    if command[-1] in self.containers
                    else (1, "")
                )
            if "stop" in command:
                if self.stop_failure:
                    return 1, ""
                for service in command[command.index("--timeout") + 2 :]:
                    self.containers[service]["running"] = False
                return 0, ""
            if "start" in command:
                assert command == ["docker", "start", self.containers["postgres"]["id"]]
                if not self.containers["postgres"]["running"]:
                    self.postgres_started += 1
                self.containers["postgres"]["running"] = True
                return 0, ""
            if command[:2] == ["systemctl", "reboot"]:
                assert (
                    json.loads((tmp_path / "state/host-maintenance.json").read_text())[
                        "stage"
                    ]
                    == "awaiting_reboot"
                )
                if self.crash_reboot:
                    raise SystemExit("Power lost after reboot intent")
                return 0, ""
            if command[:2] == ["systemctl", "list-jobs"]:
                return 0, self.jobs
            if command[:2] == ["python3", "deploy/production/release-bundle.py"]:
                if command[2] == "verify-runtime":
                    return 0, ""
                for row in self.containers.values():
                    row["running"] = True
                return int(self.reconcile_failure), ""
            pytest.fail(f"Unexpected command: {command}")

    runner = Commands()
    adapter = Adapter(root, "production", tmp_path / "state", runner)
    if os.name != "posix":
        monkeypatch.setattr(adapter, "lock", lambda **kwargs: nullcontext(10))
    system = System()
    worker = HostMaintenance(adapter, system, lambda: clock[0])
    adapter.maintenance = worker
    return adapter, worker, runner, system, clock, report


def execute(host, action="reboot_host", revision=None):
    adapter, worker, *_ = host
    return worker.execute(
        action, {"maintenance_id": IDENTITY}, revision or adapter.revision()
    )


def test_missing_postgres_health_blocks_interruption_before_backup(host):
    _adapter, worker, runner, *_ = host
    runner.postgres_health = None
    with pytest.raises(ValueError):
        execute(host)
    assert worker.read()["stage"] == "recovery_required"
    assert worker.read()["backup"] is None and not worker.read()["drain_started"]
    assert not any(
        "stop" in command or "reboot" in command or command[-1] == "maintenance"
        for command, _ in runner.calls
    )


@pytest.mark.parametrize(
    "change",
    [
        {"health": "unhealthy"},
        {"health": None},
        {"paused": True},
        {"restarting": True},
        {"running": False},
        {"id": "f" * 64},
        {"image": "sha256:" + "f" * 64},
    ],
)
def test_recovery_never_starts_writers_without_healthy_retained_postgres(
    host, monkeypatch, change
):
    adapter, worker, runner, system, *_ = host
    revision = adapter.revision()
    execute(host, revision=revision)
    system.boot = AFTER_BOOT
    original = runner.run

    def changed(command, **kwargs):
        code, output = original(command, **kwargs)
        if (
            command[:2] == ["docker", "inspect"]
            and command[3] == maintenance.POSTGRES_HEALTH_FORMAT
        ):
            return code, canonical({**json.loads(output), **change})
        return code, output

    monkeypatch.setattr(runner, "run", changed)
    with pytest.raises(ValueError):
        execute(host, revision=revision)
    assert worker.read()["stage"] == "recovery_required" and worker.owner.exists()
    assert all(
        not row["running"]
        for service, row in runner.containers.items()
        if service != "postgres"
    )
    assert not any(
        command[:3] == ["python3", "deploy/production/release-bundle.py", "reconcile"]
        for command, _ in runner.calls
    )
    monkeypatch.setattr(runner, "run", original)
    result = execute(host, "resume_host_maintenance")
    assert (
        result["data"]["maintenance"]["stage"] == "ready" and not worker.owner.exists()
    )
    assert (
        sum(command[:2] == ["systemctl", "reboot"] for command, _ in runner.calls) == 1
    )


def test_postgres_starting_health_has_a_bounded_wait_and_can_resume(host, monkeypatch):
    adapter, worker, runner, system, *_ = host
    revision = adapter.revision()
    execute(host, revision=revision)
    system.boot = AFTER_BOOT
    runner.postgres_health = "starting"
    elapsed = [0.0]
    monkeypatch.setattr(maintenance.time, "monotonic", lambda: elapsed[0])
    monkeypatch.setattr(
        maintenance.time,
        "sleep",
        lambda seconds: elapsed.__setitem__(0, elapsed[0] + seconds),
    )
    with pytest.raises(ValueError):
        execute(host, revision=revision)
    assert elapsed[0] == 180 and worker.read()["stage"] == "recovery_required"
    runner.postgres_health = "healthy"
    assert (
        execute(host, "resume_host_maintenance")["data"]["maintenance"]["stage"]
        == "ready"
    )


def package_commands(host, monkeypatch, *, failure=None):
    _adapter, worker, runner, *_ = host
    original = runner.run
    calls = []

    def run(command, **kwargs):
        if command[0] != "/usr/bin/python3" or not command[1].endswith(
            "ubuntu_update.py"
        ):
            return original(command, **kwargs)
        runner.calls.append((command, kwargs))
        action = command[2]
        calls.append(action)
        assert kwargs["timeout"] is None and kwargs["stdout_only"]
        assert command[command.index("--id") + 1] == IDENTITY
        assert command[command.index("--fingerprint") + 1] == "e" * 64
        if action not in {"prepare", "finalize"}:
            assert all(not row["running"] for row in runner.containers.values())
        if action == failure:
            return 1, "private package repository output"
        if action == "finalize":
            assert worker.read()["stage"] == "ready"
            assert all(row["running"] for row in runner.containers.values())
            return 0, canonical(
                {
                    "format": 1,
                    "id": IDENTITY,
                    "fingerprint": "e" * 64,
                    "retention": "applied",
                }
            )
        return 0, canonical(
            {
                "format": 1,
                "id": IDENTITY,
                "fingerprint": "e" * 64,
                "stage": "prepared" if action == "prepare" else "installed",
                "count": 2,
                "updated": worker.clock(),
                "reboot_required": True,
            }
        )

    monkeypatch.setattr(runner, "run", run)
    return calls


def test_security_installation_is_between_verified_backup_drain_and_reboot(
    host, monkeypatch
):
    adapter, worker, runner, system, *_ = host
    calls = package_commands(host, monkeypatch)
    arguments = {"maintenance_id": IDENTITY, "package_fingerprint": "e" * 64}
    revision = adapter.revision()
    result = worker.execute("apply_security_updates", arguments, revision)
    assert result["maintenance_pending"] is True and calls == ["prepare", "install"]
    names = [
        command[2]
        if command[0] == "/usr/bin/python3"
        else "backup"
        if command[-1] == "maintenance"
        else "stop"
        if "stop" in command
        else "reboot"
        if command[:2] == ["systemctl", "reboot"]
        else "other"
        for command, _ in runner.calls
    ]
    assert (
        names.index("prepare")
        < names.index("backup")
        < names.index("stop")
        < names.index("install")
        < names.index("reboot")
    )
    system.boot = AFTER_BOOT
    result = worker.execute("apply_security_updates", arguments, revision)
    assert result["data"]["maintenance"]["kind"] == "security_updates"
    assert result["data"]["maintenance"]["package_stage"] == "installed"
    assert result["data"]["maintenance"]["reboot_confirmed"] is True
    assert calls == ["prepare", "install", "finalize"]
    assert result["data"]["maintenance"]["package_cleanup"] == "complete"


def test_interrupted_packages_are_recovered_before_writers_and_without_a_second_reboot(
    host, monkeypatch
):
    adapter, worker, runner, *_ = host
    calls = package_commands(host, monkeypatch, failure="install")
    with pytest.raises(ValueError, match="requires recovery"):
        worker.execute(
            "apply_security_updates",
            {"maintenance_id": IDENTITY, "package_fingerprint": "e" * 64},
            adapter.revision(),
        )
    assert worker.read()["stage"] == "recovery_required"
    assert not any(
        command[:2] == ["systemctl", "reboot"] for command, _ in runner.calls
    )
    for row in runner.containers.values():
        row["running"] = True
    result = execute(host, "resume_host_maintenance")
    assert calls == ["prepare", "install", "recover", "finalize"]
    assert result["data"]["maintenance"]["package_stage"] == "installed"
    assert result["data"]["maintenance"]["reboot_confirmed"] is False
    assert all(row["running"] for row in runner.containers.values())
    assert not any(
        command[:2] == ["systemctl", "reboot"] for command, _ in runner.calls
    )


def test_package_preparation_failure_does_not_drain_or_reboot(host, monkeypatch):
    adapter, worker, runner, *_ = host
    calls = package_commands(host, monkeypatch, failure="prepare")
    with pytest.raises(ValueError, match="requires recovery"):
        worker.execute(
            "apply_security_updates",
            {"maintenance_id": IDENTITY, "package_fingerprint": "e" * 64},
            adapter.revision(),
        )
    assert not worker.read()["package_started"]
    assert all(row["running"] for row in runner.containers.values())
    assert not any(command[-1] == "maintenance" for command, _ in runner.calls)
    execute(host, "resume_host_maintenance")
    assert calls == ["prepare", "finalize"]


def test_cleanup_failure_keeps_local_recovery_and_retries_without_interruption(
    host, monkeypatch
):
    adapter, worker, runner, system, *_ = host
    calls = package_commands(host, monkeypatch, failure="finalize")
    arguments = {"maintenance_id": IDENTITY, "package_fingerprint": "e" * 64}
    revision = adapter.revision()
    worker.execute("apply_security_updates", arguments, revision)
    system.boot = AFTER_BOOT
    result = worker.execute("apply_security_updates", arguments, revision)
    assert result["data"]["maintenance"]["stage"] == "ready"
    assert result["data"]["maintenance"]["package_cleanup"] == "unavailable"
    assert not worker.owner.exists()
    assert calls == ["prepare", "install", "finalize"]
    with pytest.raises(ValueError, match="cleanup before new maintenance"):
        worker.execute("reboot_host", {"maintenance_id": "b" * 32}, adapter.revision())
    assert worker.read()["id"] == IDENTITY
    before = len(runner.calls)
    package_commands(host, monkeypatch)
    result = execute(host, "resume_host_maintenance")
    assert result["data"]["maintenance"]["package_cleanup"] == "complete"
    assert all(
        "stop" not in command and "start" not in command and "reboot" not in command
        for command, _ in runner.calls[before:]
    )


@pytest.mark.parametrize("offset", [-1, 61])
def test_scheduled_reboot_rejects_closed_window_before_saving_intent(host, offset):
    adapter, worker, runner, _system, clock, _ = host
    start = clock[0]
    arguments = {
        "maintenance_id": IDENTITY,
        "window": {"opens": start, "closes": start + 60},
    }
    clock[0] += offset
    with pytest.raises(ValueError, match="start window is closed"):
        worker.execute("reboot_host", arguments, adapter.revision())
    assert not worker.path.exists() and not worker.owner.exists()
    assert all(row["running"] for row in runner.containers.values())


def test_backup_that_exceeds_window_finishes_without_starting_disruption(
    host, monkeypatch
):
    adapter, worker, runner, _system, clock, _ = host
    arguments = {
        "maintenance_id": IDENTITY,
        "package_fingerprint": "e" * 64,
        "window": {"opens": clock[0], "closes": clock[0] + 60},
    }
    calls = package_commands(host, monkeypatch)
    original = worker.fresh_backup

    def slow_backup(*args):
        result = original(*args)
        clock[0] += 61
        return result

    monkeypatch.setattr(worker, "fresh_backup", slow_backup)
    revision = adapter.revision()
    result = worker.execute("apply_security_updates", arguments, revision)
    assert result["exit_code"] == 1 and result["window_skipped"] is True
    assert calls == ["prepare", "finalize"]
    assert worker.read()["stage"] == "ready" and not worker.read()["drain_started"]
    assert not worker.owner.exists()
    assert all(row["running"] for row in runner.containers.values())
    assert not any(
        "stop" in command or "reboot" in command for command, _ in runner.calls
    )
    replay = worker.execute("apply_security_updates", arguments, revision)
    assert replay == result
    assert calls == ["prepare", "finalize", "finalize"]
    assert not any(
        "stop" in command or "reboot" in command for command, _ in runner.calls
    )


@pytest.mark.parametrize("stopped", [False, True])
def test_window_expiry_after_uncertain_shutdown_never_starts_late_disruption(
    host, monkeypatch, stopped
):
    adapter, worker, runner, system, clock, _ = host
    arguments = {
        "maintenance_id": IDENTITY,
        "window": {"opens": clock[0], "closes": clock[0] + 60},
    }
    revision = adapter.revision()
    original = runner.run

    def interrupt(command, **kwargs):
        if "stop" in command:
            if stopped:
                original(command, **kwargs)
            raise SystemExit("lost process after shutdown intent")
        return original(command, **kwargs)

    monkeypatch.setattr(runner, "run", interrupt)
    with pytest.raises(SystemExit):
        worker.execute("reboot_host", arguments, revision)
    assert worker.read()["drain_started"]
    clock[0] += 61
    monkeypatch.setattr(runner, "run", original)
    if not stopped:
        before = len(runner.calls)
        with pytest.raises(ValueError, match="requires recovery"):
            worker.execute("reboot_host", arguments, revision)
        assert worker.read()["stage"] == "recovery_required"
        assert not any(
            "stop" in command or "reboot" in command
            for command, _ in runner.calls[before:]
        )
    else:
        assert worker.execute("reboot_host", arguments, revision)["maintenance_pending"]
        system.boot = AFTER_BOOT
        assert (
            worker.execute("reboot_host", arguments, revision)["data"]["maintenance"][
                "stage"
            ]
            == "ready"
        )


def test_reboot_persists_and_recovers_once_with_same_database_container(host):
    adapter, worker, runner, system, clock, _ = host
    before = adapter.revision()
    first = execute(host, revision=before)
    assert first["maintenance_pending"] and worker.owner.exists()
    assert worker.read()["backup"]["signature_checks"] == "passed"
    assert not any(row["running"] for row in runner.containers.values())
    assert worker.can_continue("reboot_host", {"maintenance_id": IDENTITY}, before)
    clock[0] += 20
    assert execute(host, revision=before)["maintenance_pending"]
    system.boot = AFTER_BOOT
    result = execute(host, revision=before)
    assert result["data"]["maintenance"]["reboot_confirmed"]
    assert result["data"]["maintenance"]["stage"] == "ready"
    assert not worker.owner.exists()
    count = len(runner.calls)
    assert execute(host, revision=before) == result
    assert all(
        command == show_command() or command[-1] == "policy"
        for command, _ in runner.calls[count:]
    )
    commands = [command for command, _ in runner.calls]
    assert sum(command[:2] == ["systemctl", "reboot"] for command in commands) == 1
    stops = [command for command in commands if "stop" in command]
    assert stops[0][-5:] == ["admin", "core", "dns", "mdm", "proxy"]
    assert stops[1][-1] == "relay" and "deploy/relay.compose.yml" in stops[1]
    assert stops[2][-1] == "postgres"


@pytest.mark.parametrize("failure", ["exit", "schema", "old", "incomplete"])
def test_backup_failure_blocks_every_shutdown(host, failure):
    _, worker, runner, _, _, _ = host
    if failure == "exit":
        runner.backup_failure = True
    else:
        runner.backup_override = {
            "schema": '{"format":1,"schema":{"alembic":"different"}}',
            "old": '{"completed_at":1}',
            "incomplete": "{}",
        }[failure]
    with pytest.raises(ValueError, match="requires recovery"):
        execute(host)
    assert worker.read()["stage"] == "recovery_required"
    assert not any(
        "stop" in command or "reboot" in command for command, _ in runner.calls
    )
    execute(host, "resume_host_maintenance")
    assert not any("reboot" in command for command, _ in runner.calls)


def test_failed_drain_and_crashed_reboot_never_repeat_the_interrupt(host):
    adapter, worker, runner, system, _, _ = host
    runner.crash_reboot = True
    before = adapter.revision()
    with pytest.raises(SystemExit):
        execute(host, revision=before)
    # Reload the protected receipt as a new executor process would.
    worker = HostMaintenance(adapter, system, worker.clock)
    adapter.maintenance = worker
    assert worker.can_continue("reboot_host", {"maintenance_id": IDENTITY}, before)
    assert worker.execute("reboot_host", {"maintenance_id": IDENTITY}, before)[
        "maintenance_pending"
    ]
    system.boot = AFTER_BOOT
    worker.execute("reboot_host", {"maintenance_id": IDENTITY}, before)
    assert sum("reboot" in command for command, _ in runner.calls) == 1


def test_shutdown_failure_and_timeout_require_explicit_recovery(host):
    adapter, worker, runner, _, clock, _ = host
    before = adapter.revision()
    runner.stop_failure = True
    with pytest.raises(ValueError):
        execute(host)
    assert not any("reboot" in command for command, _ in runner.calls)
    runner.stop_failure = False
    execute(host, "resume_host_maintenance")
    # A separate fresh reboot has a different maintenance identity in real use;
    # exercise the timeout against a retained awaiting_reboot receipt directly.
    receipt = worker.read()
    worker.save(receipt, "awaiting_reboot", reboot_requested_at=clock[0] - 181)
    with pytest.raises(ValueError):
        worker.execute("reboot_host", {"maintenance_id": IDENTITY}, before)
    assert worker.read()["stage"] == "recovery_required"
    assert adapter.release() == "v1.4.2"


@pytest.mark.parametrize("changed", ["postgres", "bundle"])
def test_recovery_rejects_changed_database_or_bundle(host, changed):
    adapter, worker, runner, system, _, report = host
    before = adapter.revision()
    execute(host, revision=before)
    system.boot = AFTER_BOOT
    if changed == "postgres":
        runner.containers["postgres"]["image"] = "sha256:" + "e" * 64
    else:
        report["current"]["identity"] = "f" * 64
    with pytest.raises(ValueError, match="requires recovery"):
        execute(host, revision=before)
    assert worker.owner.exists()
    assert not any(
        "start" in command and "--help" not in command for command, _ in runner.calls
    )


def test_resume_recovers_own_recreated_app_containers_without_new_reboot(host):
    adapter, worker, runner, system, _, _ = host
    before = adapter.revision()
    execute(host, revision=before)
    system.boot = AFTER_BOOT
    runner.reconcile_failure = True
    with pytest.raises(ValueError):
        execute(host, revision=before)
    del runner.containers["admin"]
    runner.reconcile_failure = False
    execute(host, "resume_host_maintenance")
    assert worker.read()["stage"] == "ready" and not worker.owner.exists()
    assert sum("reboot" in command for command, _ in runner.calls) == 1


def test_resume_blocks_a_pending_shutdown(host):
    _, worker, runner, _, _, _ = host
    runner.backup_failure = True
    with pytest.raises(ValueError):
        execute(host)
    runner.jobs = "25 reboot.target start waiting"
    with pytest.raises(ValueError):
        execute(host, "resume_host_maintenance")
    assert worker.owner.exists()
    assert not any(
        "start" in command and "--help" not in command for command, _ in runner.calls
    )


@pytest.mark.parametrize("field,value", [("exit_code", 137), ("oom_killed", True)])
def test_unclean_postgres_shutdown_blocks_reboot(host, field, value):
    _, worker, runner, *_ = host
    runner.containers["postgres"][field] = value
    with pytest.raises(ValueError, match="requires recovery"):
        execute(host)
    assert worker.read()["stage"] == "recovery_required"
    assert not any("reboot" in command for command, _ in runner.calls)


def test_executor_running_maintenance_receipt_survives_recreation(host, monkeypatch):
    adapter, _worker, runner, system, _, _ = host
    monkeypatch.setattr(adapter, "diagnostics", dict)
    monkeypatch.setattr(adapter, "capabilities", lambda: ["reboot_host"])
    before = adapter.revision()
    arguments = {"maintenance_id": IDENTITY}
    operation = {
        "id": "op-1",
        "host": "host-1",
        "action": "reboot_host",
        "arguments": canonical(arguments),
        "expected_revision": before,
        "fingerprint": digest(["host-1", "reboot_host", arguments, before]),
        "created": time.time(),
        "expires": time.time() + 300,
        "receipt": "receipt-1",
    }
    results = []

    def transport(request):
        if request.url.path.endswith("/claim"):
            return httpx.Response(200, json={"operation": operation})
        if "/operations/" in request.url.path:
            results.append(json.loads(request.content))
        return httpx.Response(200, json={"ok": True})

    def process():
        return Executor(
            adapter,
            "https://ops.example.test",
            "host-1",
            "a" * 48,
            httpx.MockTransport(transport),
        )

    process().once()
    assert results[-1]["status"] == "running"
    system.boot = AFTER_BOOT
    process().once()
    process().once()
    assert [row["status"] for row in results] == ["running", "succeeded", "succeeded"]
    assert sum("reboot" in command for command, _ in runner.calls) == 1
    with sqlite3.connect(process().ledger) as connection:
        assert (
            connection.execute("SELECT status FROM receipts").fetchone()[0]
            == "succeeded"
        )


@pytest.mark.skipif(
    os.name != "posix", reason="Linux file descriptors and shared locks"
)
def test_durable_owner_blocks_shell_bundle_and_other_executor_actions(host):
    adapter, worker, *_ = host
    worker.owner.write_text(IDENTITY + "\n")
    with pytest.raises(ValueError, match="existing host maintenance"), adapter.lock():
        pytest.fail("Unrelated operation acquired maintenance ownership")
    result = subprocess.run(
        ["bash", "-c", "source deploy/operations-lock.sh"],
        cwd=adapter.root,
        capture_output=True,
        check=False,
    )
    assert result.returncode == 75
    spec = importlib.util.spec_from_file_location(
        "bundle_maintenance_test", REPO / "deploy/production/release-bundle.py"
    )
    bundle = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(bundle)
    with pytest.raises(ValueError), bundle.locks(adapter.root / ".deploy"):
        pytest.fail("Bundle mutation bypassed maintenance ownership")
    with adapter.lock(maintenance_id=IDENTITY) as descriptor:
        env = dict(
            os.environ,
            VIDI_MAINTENANCE_ID=IDENTITY,
            VIDI_OPERATIONS_LOCK_FD=str(descriptor),
        )
        result = subprocess.run(
            ["bash", "-c", "source deploy/operations-lock.sh"],
            cwd=adapter.root,
            env=env,
            pass_fds=(descriptor,),
            capture_output=True,
            check=False,
        )
        assert result.returncode == 0, result.stderr
    worker.owner.unlink()
    worker.owner.symlink_to(adapter.root / "absent")
    with (
        pytest.raises(ValueError, match="Invalid maintenance owner"),
        adapter.lock(maintenance_id=IDENTITY),
    ):
        pytest.fail("Dangling owner symlink accepted")


def test_machine_receipt_excludes_stderr(tmp_path):
    code, output = Runner(tmp_path).run(
        [
            sys.executable,
            "-c",
            'import sys; print("private log", file=sys.stderr); print("{}")',
        ],
        stdout_only=True,
    )
    assert code == 0 and output.strip() == "{}"


@pytest.mark.parametrize("state", ["busy", "unavailable"])
def test_native_updater_must_be_coordinated_and_idle_before_maintenance(host, state):
    _adapter, worker, runner, *_ = host
    runner.native_updates = state
    assert worker.status()["update_coordination"] == state
    assert not worker.enabled()
    with pytest.raises(ValueError, match="prerequisites"):
        execute(host)
    assert worker.read() is None and not worker.owner.exists()
    assert not any(
        "stop" in command or "reboot" in command for command, _ in runner.calls
    )


def test_pending_external_shutdown_blocks_new_maintenance_before_backup(host):
    _adapter, worker, runner, *_ = host
    runner.jobs = "42 reboot.target start waiting"
    with pytest.raises(ValueError, match="requires recovery"):
        execute(host)
    assert worker.read()["stage"] == "recovery_required"
    assert not any(
        command[-1] == "maintenance" or "stop" in command or "reboot" in command
        for command, _ in runner.calls
    )


def test_maintenance_allowlist_and_corrupt_receipt(host):
    _, worker, *_ = host
    for arguments in (
        {},
        {"maintenance_id": "a" * 31},
        {"maintenance_id": IDENTITY, "command": "reboot"},
    ):
        with pytest.raises(ValueError):
            validate("reboot_host", arguments, "production")
    with pytest.raises(ValueError):
        validate("reboot_host", {"maintenance_id": IDENTITY}, "verifier")
    worker.path.write_text('{"secret":"never publish"}')
    assert worker.status()["receipt_unavailable"]
    assert "never publish" not in canonical(worker.status())


def test_maintenance_receipt_records_all_seven_service_identities(host):
    _adapter, worker, *_ = host
    execute(host)
    assert set(worker.read()["containers"]) == set(SERVICES)
    assert "relay" in worker.read()["containers"]


def test_pre_relay_maintenance_receipt_requires_fresh_review(host):
    _adapter, worker, runner, *_ = host
    receipt = {
        "id": IDENTITY,
        "fingerprint": "a" * 64,
        "release": "v1.4.2",
        "bundle": "b" * 64,
        "boot_before": BOOT,
        "created": 100.0,
        "updated": 100.0,
        "stage": "draining",
        "containers": {
            service: runner.containers[service]
            for service in SERVICES
            if service != "relay"
        },
    }
    worker.path.write_text(canonical(receipt))
    with pytest.raises(ValueError, match="Pre-Relay maintenance receipt"):
        worker.read()
    assert worker.status()["receipt_unavailable"] is True
    assert (
        worker.can_continue("reboot_host", {"maintenance_id": IDENTITY}, "revision")
        is False
    )


def test_maintenance_refuses_to_continue_when_relay_did_not_stop(host, monkeypatch):
    _adapter, worker, runner, *_ = host
    original = runner.run

    def relay_still_running(command, **kwargs):
        result = original(command, **kwargs)
        if "stop" in command and command[-1] == "relay":
            runner.containers["relay"]["running"] = True
        return result

    monkeypatch.setattr(runner, "run", relay_still_running)
    with pytest.raises(ValueError, match="requires recovery"):
        execute(host)
    assert worker.read()["stage"] == "recovery_required"
    assert runner.containers["postgres"]["running"]
    assert not any(
        command[-1] == "postgres" for command, _ in runner.calls if "stop" in command
    )
