import copy
import hashlib
import json
from contextlib import contextmanager
from pathlib import Path
from types import SimpleNamespace

import pytest
from vidi_ops import ubuntu_update as update


class Cache(dict):
    broken_count = 0

    def __iter__(self):
        return iter(self.values())

    def open(self):
        pass

    def clear(self):
        pass

    def get_changes(self):
        return [package for package in self if package.marked_upgrade]


def package(name, version="1.0", *, current=6):
    value = SimpleNamespace(
        name=name,
        installed=SimpleNamespace(version=version),
        is_installed=True,
        is_auto_installed=False,
        _pkg=SimpleNamespace(current_state=current, selected_state=1, inst_state=0),
        versions=[SimpleNamespace(version="1.1", record={"SHA256": "c" * 64})],
        marked_delete=False,
        marked_downgrade=False,
        marked_reinstall=False,
        marked_install=False,
        marked_upgrade=False,
    )

    def mark_install(**_kwargs):
        value.marked_upgrade = value.installed.version != value.candidate.version

    value.mark_install = mark_install
    return value


@pytest.fixture
def plan(tmp_path, monkeypatch):
    cache = Cache(reviewed=package("reviewed"), unrelated=package("unrelated"))
    native = SimpleNamespace(
        apt_pkg=SimpleNamespace(
            CURSTATE_INSTALLED=6,
            SELSTATE_HOLD=2,
            INSTSTATE_REINSTREQ=1,
            config=SimpleNamespace(clear=lambda *_: None, set=lambda *_: None),
        ),
        is_dpkg_journal_dirty=lambda: False,
    )
    record = {
        "format": 1,
        "id": "a" * 32,
        "fingerprint": "b" * 64,
        "created": 1000,
        "updated": 1000,
        "stage": "prepared",
        "packages": [
            {
                "name": "reviewed",
                "installed": "1.0",
                "candidate": "1.1",
                "sha256": "c" * 64,
                "security": True,
            }
        ],
        "baseline": "d" * 64,
        "other_packages": update.other_packages(cache, {"reviewed"}),
        "indexes": "e" * 64,
        "sources": "f" * 64,
    }
    path = tmp_path / (record["id"] + ".json")
    path.write_text(json.dumps(record))
    monkeypatch.setattr(update, "hash_status", lambda: record["baseline"])

    @contextmanager
    def retained_cache(*_args, **_kwargs):
        yield native, cache, tmp_path / "archives"

    monkeypatch.setattr(update, "retained_cache", retained_cache)
    monkeypatch.setattr(update, "install_progress", lambda _: None)
    monkeypatch.setattr(update, "verify_downloads", lambda *_: None)
    monkeypatch.setattr(update.storage, "unpack_capacity", lambda *_: None)
    # Capture and restore environment assignments even on early assertion failure.
    monkeypatch.setenv("DEBIAN_FRONTEND", "noninteractive")
    monkeypatch.setenv("APT_LISTCHANGES_FRONTEND", "none")
    monkeypatch.setenv("TMPDIR", str(tmp_path))
    return tmp_path, path, record, native, cache


@pytest.mark.parametrize("change", ["version", "hold", "partial", "error"])
def test_recovery_rejects_unrelated_changes_before_package_mutation(plan, change):
    state, path, record, _native, cache = plan
    value = cache["unrelated"]
    if change == "version":
        value.installed.version = "9.0"
    elif change == "hold":
        value._pkg.selected_state = 2
    elif change == "partial":
        value._pkg.current_state = 1
    else:
        value._pkg.inst_state = 1
    with pytest.raises(ValueError, match="outside the reviewed"):
        update.install(state, record["id"], record["fingerprint"], recover=True)
    assert update.read_record(path)["stage"] == "prepared"


@pytest.mark.parametrize("change", ["hold", "version", "checksum"])
def test_recovery_rejects_changed_reviewed_targets(plan, change):
    state, path, record, _native, cache = plan
    value = cache["reviewed"]
    if change == "hold":
        value._pkg.selected_state = 2
    elif change == "version":
        value.installed.version = "9.0"
    else:
        value.versions[0].record["SHA256"] = "0" * 64
    with pytest.raises(ValueError):
        update.install(state, record["id"], record["fingerprint"], recover=True)
    assert update.read_record(path)["stage"] == "prepared"


def test_interrupted_install_requires_recovery_and_lost_success_is_not_repeated(plan):
    state, path, record, _native, cache = plan
    update.save(path, record, "installing")
    with pytest.raises(ValueError, match="fresh recovery review"):
        update.install(state, record["id"], record["fingerprint"])
    # A native install completed but its acknowledgement was lost. Actual state
    # settles the receipt without invoking commit or reinstalling the package.
    cache["reviewed"].installed.version = "1.1"
    result = update.install(state, record["id"], record["fingerprint"])
    assert result["stage"] == "installed"
    assert update.read_record(path)["stage"] == "installed"


def test_failed_native_acknowledgement_retains_recovery_and_observes_real_state(plan):
    state, path, record, _native, cache = plan
    calls = []

    def commit(**kwargs):
        assert kwargs["allow_unauthenticated"] is False
        assert update.read_record(path)["stage"] == "installing"
        calls.append(True)
        cache["reviewed"].installed.version = "1.1"
        raise SystemError("native private failure")

    cache.commit = commit
    with pytest.raises(SystemError):
        update.install(state, record["id"], record["fingerprint"])
    assert update.read_record(path)["stage"] == "recovery_required"
    result = update.install(state, record["id"], record["fingerprint"], recover=True)
    assert result["stage"] == "installed" and len(calls) == 1


def test_new_install_rejects_changed_database_before_commit(plan, monkeypatch):
    state, path, record, _native, _cache = plan
    monkeypatch.setattr(update, "hash_status", lambda: "0" * 64)
    with pytest.raises(ValueError, match="changed after preparation"):
        update.install(state, record["id"], record["fingerprint"])
    assert update.read_record(path)["stage"] == "prepared"


def test_low_capacity_blocks_install_before_durable_package_intent(plan, monkeypatch):
    state, path, record, _native, cache = plan

    def reject(*_):
        raise ValueError("Insufficient filesystem capacity")

    monkeypatch.setattr(update.storage, "unpack_capacity", reject)
    cache.commit = lambda **_: pytest.fail(
        "Package mutation preceded storage admission"
    )
    with pytest.raises(ValueError, match="Insufficient filesystem"):
        update.install(state, record["id"], record["fingerprint"], recover=True)
    assert update.read_record(path)["stage"] == "prepared"


@pytest.mark.parametrize(
    "change", ["unrelated_version", "unrelated_partial", "hold", "version"]
)
def test_merged_journal_must_remain_within_reviewed_package_set(plan, change):
    _state, _path, record, native, cache = plan
    update.validate_journal_cache(native, cache, record)
    if change == "unrelated_version":
        cache["unrelated"].installed.version = "9.0"
    elif change == "unrelated_partial":
        cache["unrelated"]._pkg.current_state = 1
    elif change == "hold":
        cache["reviewed"]._pkg.selected_state = 2
    else:
        cache["reviewed"].installed.version = "9.0"
    with pytest.raises(ValueError):
        update.validate_journal_cache(native, cache, record)


def test_journal_replay_retains_frontend_lock_but_releases_backend(plan, monkeypatch):
    state, _path, record, native, _cache = plan
    held, events = set(), []
    dirty = True
    monkeypatch.setattr(update, "DPKG_STATUS", state / "status")

    @contextmanager
    def lock(path):
        name = Path(path).name
        held.add(name)
        try:
            yield
        finally:
            held.remove(name)

    def validate(*_args):
        assert held == {"lock-frontend", "lock"}
        events.append("validated")

    def intent():
        assert held == {"lock-frontend", "lock"}
        events.append("intent saved")

    def run(command, **kwargs):
        nonlocal dirty
        assert held == {"lock-frontend"}
        assert command == [
            "/usr/bin/dpkg",
            "--force-confdef",
            "--force-confold",
            "--configure",
            "--pending",
        ]
        assert kwargs["env"]["DPKG_FRONTEND_LOCKED"] == "1"
        assert kwargs["env"]["DEBIAN_FRONTEND"] == "noninteractive"
        assert kwargs["env"]["APT_LISTCHANGES_FRONTEND"] == "none"
        assert kwargs["stdout"] == kwargs["stderr"] == update.subprocess.DEVNULL
        events.append("native replay")
        dirty = False

    native.apt_pkg.FileLock = lock
    native.is_dpkg_journal_dirty = lambda: dirty
    monkeypatch.setattr(update, "validate_journal", validate)
    monkeypatch.setattr(update.subprocess, "run", run)
    update.recover_journal(native, record, state, intent)
    assert events == ["validated", "intent saved", "native replay"]
    assert not held

    def no_space(*_args):
        raise ValueError("Insufficient filesystem capacity")

    dirty = True
    events.clear()
    monkeypatch.setattr(update.storage, "unpack_capacity", no_space)
    with pytest.raises(ValueError, match="Insufficient filesystem"):
        update.recover_journal(native, record, state, intent)
    assert events == ["validated"] and not held

    def reject(*_args):
        raise ValueError("unrelated change")

    dirty = True
    events.clear()
    monkeypatch.setattr(update, "validate_journal", reject)
    with pytest.raises(ValueError, match="unrelated"):
        update.recover_journal(native, record, state, intent)
    assert not events and not held


@pytest.mark.parametrize(
    "field,value",
    [
        ("candidate", "1.1\ncommand"),
        ("sha256", "0"),
        ("security", 1),
        ("name", "../../status"),
        ("installed", "1.0\n"),
    ],
)
def test_corrupt_package_identity_is_rejected_before_recovery(plan, field, value):
    state, path, record, _native, _cache = plan
    corrupted = copy.deepcopy(record)
    corrupted["packages"][0][field] = value
    path.write_text(json.dumps(corrupted))
    with pytest.raises(ValueError):
        update.install(state, record["id"], record["fingerprint"], recover=True)


def test_retained_archive_tampering_is_rejected_before_configuration_or_install(
    tmp_path,
    monkeypatch,
):
    if update.os.name != "posix":
        # Windows cannot fsync a read-only descriptor. The Linux regression and
        # native Ubuntu rehearsal exercise the real package-file durability call.
        monkeypatch.setattr(update.os, "fsync", lambda _: None)
    archive = tmp_path / "package.deb"
    archive.write_bytes(b"altered package")
    checked = []
    fetcher = SimpleNamespace(
        items=[
            SimpleNamespace(
                destfile=str(archive),
                complete=True,
                is_trusted=True,
            )
        ]
    )
    native = SimpleNamespace(
        apt_pkg=SimpleNamespace(Acquire=lambda _: fetcher),
        apt=SimpleNamespace(
            progress=SimpleNamespace(base=SimpleNamespace(AcquireProgress=lambda: None))
        ),
        conffile_prompt=lambda *_: checked.append(True),
    )
    cache = SimpleNamespace(fetch_archives=lambda **_: None)
    with pytest.raises(ValueError, match="checksum"):
        update.verify_downloads(
            native,
            cache,
            [{"sha256": hashlib.sha256(b"reviewed package").hexdigest()}],
            tmp_path,
        )
    assert not checked
