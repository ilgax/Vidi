import os
from pathlib import Path
from types import SimpleNamespace

import pytest
from vidi_ops import timers
from vidi_ops.contracts import canonical, validate

pytestmark = pytest.mark.skipif(
    os.name != "posix", reason="Linux root-owned systemd definitions"
)


@pytest.fixture
def fixture(tmp_path, monkeypatch):
    class RootSystemdDirectory(type(tmp_path)):
        def lstat(self):
            info = super().lstat()
            if self == units:
                fields = list(info)
                fields[4] = 0  # uid of the simulated systemd configuration directory
                return os.stat_result(fields)
            return info

    units = RootSystemdDirectory(tmp_path / "units")
    units.mkdir()
    root = tmp_path / "runtime"
    root.mkdir()
    for name in (
        "deploy/run-backup.sh",
        "deploy/operations-lock.sh",
        "docker-compose.yml",
        ".env",
        ".deploy/image-tag.env",
    ):
        path = root / name
        path.parent.mkdir(exist_ok=True)
        path.write_text("fixture")
    state = tmp_path / "state"
    state.mkdir()
    monkeypatch.setattr(timers, "SYSTEMD", units)
    templates = tmp_path / "templates"
    templates.mkdir()
    for name in timers.TIMERS:
        for unit in (name, name.replace(".timer", ".service")):
            path = templates / unit
            path.write_bytes((timers.TEMPLATES / unit).read_bytes())
            path.chmod(0o644)
    monkeypatch.setattr(timers, "TEMPLATES", templates)
    # systemctl is simulated below, including the root-owned files it manages.
    # Keep the fixture usable by CI's unprivileged user without changing the
    # production ownership checks or requiring permission changes on the host.
    real_file_state = timers.file_state

    def root_file_state(path):
        assert path.is_relative_to(tmp_path)
        value = real_file_state(path)
        if value["kind"] == "file":
            value["uid"] = 0
        return value

    def root_chown(descriptor, uid, gid):
        assert (uid, gid) == (0, 0)
        assert Path(os.readlink(f"/proc/self/fd/{descriptor}")).parent == units

    monkeypatch.setattr(timers, "file_state", root_file_state)
    monkeypatch.setattr(timers, "os", SimpleNamespace(**vars(os)))
    monkeypatch.setattr(timers.os, "fchown", root_chown)
    loaded = {}
    calls = []
    fault = {"command": None}

    def show(name):
        value = {
            "Id": name,
            "LoadState": "not-found",
            "ActiveState": "inactive",
            "UnitFileState": "",
            "FragmentPath": "",
            "DropInPaths": "",
            "NeedDaemonReload": "no",
        }
        if name.endswith(".timer"):
            value["NextElapseUSecRealtime"] = ""
        else:
            value.update(Result="success", ExecMainStatus="0")
        value.update(loaded.get(name, {}))
        return value

    def run(command, **_kwargs):
        calls.append(command)
        if command[:2] == ["systemctl", "show"]:
            return 0, "\n".join(
                f"{key}={value}" for key, value in show(command[-1]).items()
            )
        if command[:2] == fault["command"]:
            return 1, "password=private-timer-error"
        if command[:2] == ["systemctl", "daemon-reload"]:
            for name in ("vidi-backup.timer", "vidi-backup.service"):
                loaded.setdefault(name, {}).update(
                    LoadState="loaded",
                    FragmentPath=str(units / name),
                    NeedDaemonReload="no",
                )
        elif command[:2] == ["systemctl", "enable"]:
            loaded[command[-1]].update(ActiveState="active", UnitFileState="enabled")
        else:
            assert command[:2] == ["systemd-analyze", "verify"]
            assert all(Path(path).is_file() for path in command[2:])
        return 0, ""

    adapter = SimpleNamespace(
        root=root,
        state=state,
        role="production",
        runner=SimpleNamespace(run=run),
        release=lambda: "v1.4.2",
    )
    return timers.BackupTimers(adapter), loaded, calls, fault, run


def test_missing_units_repair_activates_only_the_reviewed_schedule(fixture):
    manager, loaded, calls, _, run = fixture
    before = manager.inspect("vidi-backup.timer")
    assert before["available"] and before["repairable"] and not before["ready"]
    result = manager.repair(before["name"], before["revision"], run)
    assert result["exit_code"] == 0 and result["data"]["timer"]["ready"]
    assert "job success" in result["output"]
    for name, content in manager.desired(before["name"]).items():
        path = timers.SYSTEMD / name
        assert path.read_bytes() == content and path.stat().st_mode & 0o777 == 0o644
    assert not any(
        "start" in command or "restart" in command or "reset-failed" in command
        for command in calls
    )
    assert not any("verify" in name for name in loaded)


def test_non_root_template_ownership_blocks_repair(fixture, monkeypatch):
    manager, _, calls, _, _ = fixture
    file_state = timers.file_state

    def untrusted_template(path):
        value = file_state(path)
        if path.parent == timers.TEMPLATES and value["kind"] == "file":
            value["uid"] = 1000
        return value

    monkeypatch.setattr(timers, "file_state", untrusted_template)
    assert manager.inspect("vidi-backup.timer")["available"] is False
    assert not calls


@pytest.mark.parametrize("change", ["content", "mask", "mode", "override", "reload"])
def test_changes_after_review_do_not_modify_or_activate_units(fixture, change):
    manager, loaded, calls, _, run = fixture
    before = manager.inspect("vidi-backup.timer")
    path = timers.SYSTEMD / "vidi-backup.service"
    if change == "mask":
        path.symlink_to("/dev/null")
    elif change in {"content", "mode"}:
        path.write_text("previous")
        if change == "mode":
            path.chmod(0o666)
    elif change == "override":
        loaded[path.name] = {"DropInPaths": "/etc/systemd/system/service.d/custom.conf"}
    else:
        loaded[path.name] = {"NeedDaemonReload": "yes"}
    snapshot = timers.file_state(path)
    with pytest.raises(ValueError, match="changed"):
        manager.repair(before["name"], before["revision"], run)
    assert timers.file_state(path) == snapshot
    assert not any(
        command[1] in {"enable", "daemon-reload", "verify"} for command in calls
    )


@pytest.mark.parametrize(
    "problem", ["override", "busy", "symlink", "directory", "unmanaged"]
)
def test_foreign_overrides_or_busy_jobs_block_repair_without_side_effects(
    fixture, problem
):
    manager, loaded, calls, _, run = fixture
    name = "vidi-backup.service"
    if problem == "override":
        loaded[name] = {"DropInPaths": "/etc/systemd/system/service.d/other-owner.conf"}
    elif problem == "busy":
        loaded[name] = {"ActiveState": "activating"}
    elif problem == "unmanaged":
        loaded[name] = {"FragmentPath": "/usr/lib/systemd/system/vidi-backup.service"}
    elif problem == "directory":
        (timers.SYSTEMD / name).mkdir()
    else:
        (timers.SYSTEMD / name).symlink_to(manager.adapter.root / ".env")
    before = manager.inspect("vidi-backup.timer")
    assert not before["repairable"]
    with pytest.raises(ValueError, match="unavailable"):
        manager.repair(before["name"], before["revision"], run)
    assert all(command[:2] == ["systemctl", "show"] for command in calls)
    assert (manager.adapter.root / ".env").read_text() == "fixture"


@pytest.mark.parametrize("prior", ["damaged", "mask"])
def test_reviewed_damaged_definition_or_mask_is_restored_and_failure_evidence_retained(
    fixture, prior
):
    manager, loaded, _, _, run = fixture
    path = timers.SYSTEMD / "vidi-backup.service"
    if prior == "mask":
        path.symlink_to("/dev/null")
        loaded[path.name] = {"LoadState": "masked", "FragmentPath": "/dev/null"}
    else:
        path.write_text("damaged unit with password=private-timer-unit")
    loaded.setdefault(path.name, {}).update(
        ActiveState="failed", Result="exit-code", ExecMainStatus="1"
    )
    before = manager.inspect("vidi-backup.timer")
    assert "private-timer-unit" not in canonical(before)
    result = manager.repair(before["name"], before["revision"], run)
    assert result["exit_code"] == 0
    assert result["data"]["timer"]["service_state"] == "failed"
    assert path.is_file() and not path.is_symlink()


@pytest.mark.parametrize("failure", ["verify", "daemon-reload", "enable"])
def test_failed_validation_reload_or_activation_is_not_success_and_fresh_repair_converges(
    fixture, failure
):
    manager, _, calls, fault, run = fixture
    before = manager.inspect("vidi-backup.timer")
    fault["command"] = [
        "systemd-analyze" if failure == "verify" else "systemctl",
        failure,
    ]
    result = manager.repair(before["name"], before["revision"], run)
    assert result["exit_code"] != 0 and "private-timer-error" not in canonical(result)
    if failure == "verify":
        assert not list(timers.SYSTEMD.iterdir())
    if failure != "enable":
        assert not any(command[:2] == ["systemctl", "enable"] for command in calls)
    fault["command"] = None
    fresh = manager.inspect(before["name"])
    assert manager.repair(fresh["name"], fresh["revision"], run)["data"]["timer"][
        "ready"
    ]


def test_partial_write_can_be_repaired_after_fresh_review(fixture, monkeypatch):
    manager, _, _, _, run = fixture
    before = manager.inspect("vidi-backup.timer")
    original = timers.write_unit
    count = 0

    def interrupted(path, content):
        nonlocal count
        count += 1
        if count == 2:
            raise OSError("simulated executor interruption")
        original(path, content)

    monkeypatch.setattr(timers, "write_unit", interrupted)
    with pytest.raises(OSError):
        manager.repair(before["name"], before["revision"], run)
    fresh = manager.inspect(before["name"])
    assert not fresh["ready"] and fresh["revision"] != before["revision"]
    monkeypatch.setattr(timers, "write_unit", original)
    assert manager.repair(fresh["name"], fresh["revision"], run)["data"]["timer"][
        "ready"
    ]


def test_unavailable_command_output_never_becomes_absent_or_exported(fixture):
    manager, _, _, _, _ = fixture
    manager.adapter.runner.run = lambda *_args, **_kwargs: (
        1,
        "password=private-timer-probe",
    )
    result = manager.inspect("vidi-backup.timer")
    assert not result["available"] and not result["repairable"]
    assert "private-timer-probe" not in canonical(result)


@pytest.mark.parametrize(
    "timer,role",
    [
        ("vidi-backup.timer", "verifier"),
        ("vidi-backup-verify.timer", "production"),
        ("vidi-runner-maintenance.timer", "production"),
        ("../../custom.timer", "production"),
    ],
)
def test_timer_admission_rejects_other_role_and_arbitrary_units(timer, role):
    with pytest.raises(ValueError):
        validate("repair_timer", {"timer": timer, "timer_revision": "a" * 64}, role)


def test_timer_admission_requires_exact_review_and_fixed_arguments():
    for arguments in (
        {"timer": "vidi-backup.timer"},
        {"timer": "vidi-backup.timer", "timer_revision": "stale"},
        {
            "timer": "vidi-backup.timer",
            "timer_revision": "a" * 64,
            "command": "arbitrary",
        },
    ):
        with pytest.raises(ValueError):
            validate("repair_timer", arguments, "production")
