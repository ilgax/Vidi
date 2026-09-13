import os
import subprocess
from types import SimpleNamespace

import pytest
from vidi_ops import ubuntu_apt_guard as guard


def observed(*, state="inactive"):
    return "\n\n".join(
        f"Id={unit}\nLoadState=loaded\nActiveState={state}\nNeedDaemonReload=no\n"
        f"ExecStart={{ path=/usr/bin/python3 ; argv[]=/usr/bin/python3 {guard.HELPER} {action} ; ignore_errors=no ; start_time=[n/a] ; stop_time=[n/a] ; pid=0 ; code=(null) ; status=0/0 }}"
        for unit, action in guard.UNITS.items()
    )


def test_coordination_requires_both_loaded_guarded_and_idle_services():
    assert guard.coordination(0, observed()) == "ready"
    assert guard.coordination(0, observed(state="failed")) == "ready"
    for state in ("active", "activating", "deactivating", "reloading"):
        assert guard.coordination(0, observed(state=state)) == "busy"


@pytest.mark.parametrize(
    "change",
    [
        lambda value: value.replace("NeedDaemonReload=no", "NeedDaemonReload=yes"),
        lambda value: value.replace("LoadState=loaded", "LoadState=not-found"),
        lambda value: value.replace(guard.HELPER, "/tmp/unguarded.py"),
        lambda value: value.replace(" install ;", " update ;"),
        lambda value: value + "\n\n" + value,
        lambda value: value.split("\n\n")[0],
        lambda value: value.replace("ExecStart={", "ExecStart={ argv[]=other ;"),
        lambda value: value.replace("\nLoadState=", "\nId=wrong.service\nLoadState="),
        lambda value: value.replace(" update ;", " update extra-argument ;"),
    ],
)
def test_unavailable_coordination_never_accepts_overrides_or_partial_evidence(change):
    assert guard.coordination(0, change(observed())) == "unavailable"
    assert guard.coordination(1, observed()) == "unavailable"
    assert guard.coordination(0, "x" * 16385) == "unavailable"


@pytest.mark.skipif(
    os.name != "posix", reason="Actual Linux flock and native file descriptors"
)
def test_native_updater_defers_for_live_lock_or_durable_maintenance(
    tmp_path, monkeypatch
):
    import fcntl

    directory = tmp_path / ".deploy"
    directory.mkdir()
    calls = []
    monkeypatch.setattr(
        guard.subprocess, "run", lambda *args, **kwargs: calls.append(args)
    )
    with (directory / "operations.lock").open("a") as handle:
        fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        assert guard.run_native(tmp_path, "install") == 0
    owner = directory / "maintenance-owner"
    for identity in ("a" * 32, "corrupt receipt"):
        owner.write_text(identity)
        monkeypatch.setenv("VIDI_MAINTENANCE_ID", identity)
        assert guard.run_native(tmp_path, "update") == 0
    owner.unlink()
    owner.symlink_to(directory / "missing")
    assert guard.run_native(tmp_path, "install") == 0
    assert calls == []


@pytest.mark.skipif(
    os.name != "posix", reason="Actual Linux flock and native file descriptors"
)
def test_native_update_holds_shared_lock_until_child_finishes_and_preserves_failure(
    tmp_path, monkeypatch
):
    import fcntl

    directory = tmp_path / ".deploy"
    directory.mkdir()
    monkeypatch.setattr(guard, "policy_ready", lambda: True)
    monkeypatch.setenv("VIDI_MAINTENANCE_ID", "a" * 32)
    monkeypatch.setenv("VIDI_OPERATIONS_LOCK_FD", "99")

    def run(command, **kwargs):
        assert command == [guard.NATIVE, "install"]
        assert kwargs["stdin"] == subprocess.DEVNULL
        assert "VIDI_MAINTENANCE_ID" not in kwargs["env"]
        assert "VIDI_OPERATIONS_LOCK_FD" not in kwargs["env"]
        assert len(kwargs["pass_fds"]) == 1
        assert (
            os.fstat(kwargs["pass_fds"][0]).st_ino
            == (directory / "operations.lock").stat().st_ino
        )
        with (
            (directory / "operations.lock").open("a") as other,
            pytest.raises(BlockingIOError),
        ):
            fcntl.flock(other, fcntl.LOCK_EX | fcntl.LOCK_NB)
        return SimpleNamespace(returncode=17)

    monkeypatch.setattr(guard.subprocess, "run", run)
    assert guard.run_native(tmp_path, "install") == 17
    with (directory / "operations.lock").open("a") as other:
        fcntl.flock(other, fcntl.LOCK_EX | fcntl.LOCK_NB)


@pytest.mark.skipif(os.name != "posix", reason="Linux host lock")
def test_native_timer_never_installs_outside_dashboard_control(tmp_path, monkeypatch):
    (tmp_path / ".deploy").mkdir()
    monkeypatch.setattr(guard, "policy_ready", lambda: False)
    monkeypatch.setattr(
        guard.subprocess,
        "run",
        lambda *_args, **_kwargs: pytest.fail(
            "Uncontrolled native package installation"
        ),
    )
    with pytest.raises(ValueError, match="maintenance control"):
        guard.run_native(tmp_path, "install")


@pytest.mark.skipif(
    os.name != "posix", reason="Linux symlinks and no-follow file opening"
)
def test_invalid_lock_paths_never_run_native_updater(tmp_path, monkeypatch):
    directory = tmp_path / ".deploy"
    directory.mkdir()
    target = tmp_path / "unrelated"
    target.write_text("unchanged")
    lock = directory / "operations.lock"
    lock.symlink_to(target)
    monkeypatch.setattr(
        guard.subprocess,
        "run",
        lambda *_args, **_kwargs: pytest.fail("Native updater was admitted"),
    )
    with pytest.raises(OSError):
        guard.run_native(tmp_path, "install")
    assert target.read_text() == "unchanged"
    lock.unlink()
    os.mkfifo(lock)
    with pytest.raises(OSError):
        guard.run_native(tmp_path, "install")
    with pytest.raises(ValueError):
        guard.run_native(tmp_path, "upgrade --arbitrary")


@pytest.mark.skipif(os.name != "posix", reason="Linux durable drop-in writes")
@pytest.mark.parametrize(
    "outcome", ["success", "override", "write_failure", "policy_override"]
)
def test_install_validates_merged_units_and_restores_only_its_changes(
    tmp_path, monkeypatch, outcome
):
    monkeypatch.setattr(guard, "configuration", lambda: tmp_path)
    monkeypatch.setattr(guard, "supported", lambda: True)
    native = tmp_path / "apt.systemd.daily"
    native.write_text("fixture")
    monkeypatch.setattr(guard, "NATIVE", str(native))
    monkeypatch.setattr(guard, "SYSTEMD", tmp_path)
    policy = tmp_path / "maintenance-policy"
    policy.write_text("prior policy")
    monkeypatch.setattr(guard, "APT_POLICY", policy)
    monkeypatch.setattr(guard, "policy_ready", lambda: outcome != "policy_override")
    first = tmp_path / (next(iter(guard.UNITS)) + ".d")
    first.mkdir()
    previous = first / guard.DROP_IN
    previous.write_text("previous managed content")
    previous.chmod(0o640)
    unrelated = first / "other-owner.conf"
    unrelated.write_text("[Service]\nNice=12\n")
    calls = []
    original_write = guard.write
    interrupted = False

    def write(path, content, **kwargs):
        nonlocal interrupted
        original_write(path, content, **kwargs)
        if outcome == "write_failure" and path == previous and not interrupted:
            interrupted = True
            raise OSError("Directory sync failed after atomic replacement")

    monkeypatch.setattr(guard, "write", write)

    def run(command, **_kwargs):
        calls.append(command)
        if command == guard.show_command():
            return SimpleNamespace(
                returncode=0,
                stdout="overridden"
                if outcome == "override"
                else observed(state="active"),
            )
        assert command == ["systemctl", "daemon-reload"]
        return SimpleNamespace(returncode=0)

    monkeypatch.setattr(guard.subprocess, "run", run)
    if outcome == "success":
        guard.install()
        assert policy.read_text() == guard.POLICY_CONTENT
        for unit, action in guard.UNITS.items():
            assert (
                tmp_path / (unit + ".d") / guard.DROP_IN
            ).read_text() == guard.drop_in(action)
    else:
        with pytest.raises((ValueError, OSError)):
            guard.install()
        assert previous.read_text() == "previous managed content"
        assert previous.stat().st_mode & 0o777 == 0o640
        assert policy.read_text() == "prior policy"
        assert not (tmp_path / "apt-daily-upgrade.service.d" / guard.DROP_IN).exists()
        assert calls[-1] == ["systemctl", "daemon-reload"]
    assert unrelated.read_text() == "[Service]\nNice=12\n"
    assert not any(
        "stop" in command or "restart" in command or "enable" in command
        for command in calls
    )


def test_policy_refuses_alternate_apt_configuration_before_loading_it(monkeypatch):
    monkeypatch.setenv("APT_CONFIG", "/private/alternate")
    assert guard.policy_ready() is False
