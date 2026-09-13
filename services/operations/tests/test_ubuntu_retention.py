import hashlib
import json
import os
from pathlib import Path

import pytest
from vidi_ops import ubuntu_retention as retention

pytestmark = pytest.mark.skipif(
    os.name != "posix", reason="Linux descriptor-bound recovery cleanup"
)


def snapshot(state, number, completed, *, installed=True, closed=True):
    identity = f"{number:032x}"
    data = state / (identity + ".data")
    (data / "archives/partial").mkdir(parents=True)
    (data / "lists").mkdir()
    (data / "archives/package.deb").write_bytes(b"retained archive")
    (data / "lists/index").write_bytes(b"signed index")
    receipt = state / (identity + ".json")
    receipt.write_text(
        json.dumps(
            {
                "id": identity,
                "stage": "installed" if installed else "prepared",
                "fingerprint": "a" * 64,
            }
        )
    )
    value = {
        "format": 1,
        "id": identity,
        "fingerprint": "a" * 64,
        "completed": completed,
        "installed": installed,
        "receipt": hashlib.sha256(receipt.read_bytes()).hexdigest(),
    }
    if closed:
        (state / (identity + ".closed")).write_text(json.dumps(value))
    return identity, data, receipt, value


def host_ready(state, identity, *, started=True):
    (state.parent / "host-maintenance.json").write_text(
        json.dumps(
            {
                "id": identity,
                "package_fingerprint": "a" * 64,
                "kind": "security_updates",
                "stage": "ready",
                "package_started": started,
                "local_completed_at": 1000,
            }
        )
    )


def test_retention_keeps_unfinished_current_recent_and_two_successes(tmp_path):
    values = [
        snapshot(
            tmp_path, number, number * 1000, installed=number < 5, closed=number != 1
        )
        for number in range(1, 7)
    ]
    recent = snapshot(tmp_path, 7, 999999, installed=False)
    retention.prune(tmp_path, values[0][0], now=1000000)
    assert [value[1].exists() for value in values] == [
        True,
        False,
        True,
        True,
        False,
        False,
    ]
    assert recent[1].exists()


@pytest.mark.parametrize(
    "field,value",
    [
        ("stage", "restoring"),
        ("stage", "recovery_required"),
        ("id", "b" * 32),
        ("package_started", 1),
        ("local_completed_at", None),
    ],
)
def test_package_install_success_alone_cannot_authorize_cleanup(tmp_path, field, value):
    state = tmp_path / "security-updates"
    state.mkdir()
    identity, data, _receipt, _ = snapshot(state, 1, 1000, closed=False)
    host_ready(state, identity)
    path = tmp_path / "host-maintenance.json"
    host = json.loads(path.read_bytes())
    host[field] = value
    path.write_text(json.dumps(host))
    with pytest.raises(ValueError, match="Local host recovery"):
        retention.close(
            state, identity, "a" * 64, lambda path: json.loads(path.read_bytes())
        )
    assert data.exists() and not list(state.glob("*.closed"))


def test_failed_preparation_can_close_only_after_service_recovery(tmp_path):
    state = tmp_path / "security-updates"
    state.mkdir()
    identity, data, receipt, _ = snapshot(state, 1, 1000, installed=False, closed=False)
    receipt.unlink()  # Preparation lost power before publishing its receipt.
    host_ready(state, identity, started=False)
    first = retention.close(
        state, identity, "a" * 64, lambda _: pytest.fail("No package receipt exists")
    )
    assert first == retention.close(
        state, identity, "a" * 64, lambda _: pytest.fail("No receipt")
    )
    assert data.exists()  # Current and recent inputs remain protected.
    retention.prune(state, "b" * 32, now=1000000)
    assert not data.exists() and not list(state.glob("*.closed"))


@pytest.mark.parametrize(
    "stage", ["prepared", "installing", "recovery_required", "missing"]
)
def test_started_packages_require_exact_installed_receipt_to_close(tmp_path, stage):
    state = tmp_path / "security-updates"
    state.mkdir()
    identity, _data, receipt, _ = snapshot(state, 1, 1000, closed=False)
    host_ready(state, identity)
    if stage == "missing":
        receipt.unlink()
    else:
        value = json.loads(receipt.read_bytes())
        value["stage"] = stage
        receipt.write_text(json.dumps(value))
    with pytest.raises(ValueError):
        retention.close(
            state, identity, "a" * 64, lambda path: json.loads(path.read_bytes())
        )
    assert not list(state.glob("*.closed"))


@pytest.mark.parametrize("fault", ["symlink", "fifo", "receipt_changed"])
def test_cleanup_does_not_cross_data_boundary_or_changed_evidence(tmp_path, fault):
    identity, data, receipt, _ = snapshot(tmp_path, 1, 1000, installed=False)
    external = tmp_path / "external"
    external.mkdir()
    sentinel = external / "keep"
    sentinel.write_bytes(b"keep")
    if fault == "symlink":
        (data / "escape").symlink_to(external, target_is_directory=True)
    elif fault == "fifo":
        os.mkfifo(data / "pipe")
    else:
        receipt.write_text("{}")
    with pytest.raises(ValueError):
        retention.prune(tmp_path, "b" * 32, now=1000000)
    assert sentinel.read_bytes() == b"keep"
    assert (data / "archives/package.deb").exists()
    assert (tmp_path / (identity + ".closed")).exists()


@pytest.mark.parametrize("failure", ["data_removed", "receipt_removed"])
def test_interrupted_cleanup_keeps_authorization_until_every_input_is_removed(
    tmp_path, monkeypatch, failure
):
    identity, data, receipt, _ = snapshot(tmp_path, 1, 1000, installed=False)
    unlink, rmdir = os.unlink, os.rmdir

    def interrupt_unlink(path, **kwargs):
        unlink(path, **kwargs)
        if str(path) == receipt.name and failure == "receipt_removed":
            raise OSError("lost acknowledgement after unlink")

    def interrupt_rmdir(path, **kwargs):
        rmdir(path, **kwargs)
        if str(path) == data.name and failure == "data_removed":
            raise OSError("lost acknowledgement after rmdir")

    with monkeypatch.context() as scoped:
        scoped.setattr(os, "unlink", interrupt_unlink)
        scoped.setattr(os, "rmdir", interrupt_rmdir)
        with pytest.raises(OSError, match="lost acknowledgement"):
            retention.prune(tmp_path, "b" * 32, now=1000000)
    assert (tmp_path / (identity + ".closed")).exists()
    retention.prune(tmp_path, "b" * 32, now=1000000)
    assert not data.exists() and not receipt.exists()
    assert not (tmp_path / (identity + ".closed")).exists()


def test_storage_quota_rejects_growth_without_deleting_unfinished_inputs(
    tmp_path, monkeypatch
):
    _identity, data, *_ = snapshot(tmp_path, 1, 1000, closed=False)
    monkeypatch.setattr(retention, "MAX_BYTES", 32)
    with pytest.raises(ValueError, match="storage limit"):
        retention.reserve(tmp_path, 100)
    assert (data / "archives/package.deb").exists()


def test_same_filesystem_boundary_is_checked_before_tree_removal(tmp_path):
    _identity, data, *_ = snapshot(tmp_path, 1, 1000, installed=False)
    descriptor = os.open(data, os.O_RDONLY | os.O_DIRECTORY)
    try:
        with pytest.raises(ValueError, match="boundary"):
            retention.walk_directory(
                descriptor, os.fstat(descriptor).st_dev + 1, remove=True
            )
    finally:
        os.close(descriptor)
    assert (data / "archives/package.deb").exists()


def test_bind_mount_on_same_device_blocks_cleanup(tmp_path, monkeypatch):
    _identity, data, *_ = snapshot(tmp_path, 1, 1000, installed=False)
    read_text = Path.read_text

    def mountinfo(path, **kwargs):
        if str(path) == "/proc/self/mountinfo":
            return f"50 21 8:1 /retained {data}/archives rw - ext4 /dev/test rw\n"
        return read_text(path, **kwargs)

    monkeypatch.setattr(Path, "read_text", mountinfo)
    with pytest.raises(ValueError, match="nested mount"):
        retention.prune(tmp_path, "b" * 32, now=1000000)
    assert (data / "archives/package.deb").exists()
