import hashlib
import os
import shutil
import stat
import subprocess
import tarfile
from pathlib import Path
from types import SimpleNamespace

import pytest
from vidi_ops import ubuntu_storage as storage


@pytest.fixture
def disks(tmp_path, monkeypatch):
    root = tmp_path / "root"
    root.mkdir()
    for relative in (
        "boot/efi",
        "usr",
        "var/tmp",
        "var/lib/dpkg",
        "var/log",
        "archives",
    ):
        (root / relative).mkdir(parents=True, exist_ok=True)
    mounts = {root: 1}
    usages = {}

    def mount(
        path,
        *,
        free=64 * storage.GIB,
        inodes=1000000,
        fixed_inodes=True,
        readonly=False,
    ):
        mounts[path] = max(mounts.values()) + 1
        usages[mounts[path]] = SimpleNamespace(
            f_frsize=4096,
            f_bavail=free // 4096,
            f_files=2000000 if fixed_inodes else 0,
            f_favail=inodes,
            f_flag=int(readonly),
        )

    mount(root)
    original_stat = Path.stat

    def device(path):
        return max(
            (item for item in mounts if path == item or item in path.parents),
            key=lambda item: len(item.parts),
        )

    def path_stat(path, **kwargs):
        value = original_stat(path, **kwargs)
        if path == root or root in path.parents:
            fields = list(value)
            fields[2] = mounts[device(path)]
            return os.stat_result(fields)
        return value

    monkeypatch.setattr(Path, "stat", path_stat)
    monkeypatch.setattr(
        storage.os,
        "statvfs",
        lambda path: usages[mounts[device(Path(path))]],
        raising=False,
    )
    monkeypatch.setattr(storage.os, "ST_RDONLY", 1, raising=False)
    return root, mount, usages, mounts


def test_shared_filesystem_charges_both_download_and_retained_copies(disks):
    root, mount, *_ = disks
    mount(root, free=5 * storage.GIB)
    budget = storage.Capacity()
    budget.add(root / "archives", 3 * storage.GIB, 1)
    budget.add(root / "var/tmp", 2 * storage.GIB, 1)
    with pytest.raises(ValueError, match="Insufficient filesystem"):
        budget.check()


@pytest.mark.parametrize("fault", ["bytes", "inodes", "readonly", "remounted"])
def test_separate_destination_cannot_borrow_root_capacity(disks, fault):
    root, mount, usages, mounts = disks
    mount(root / "boot")
    budget = storage.Capacity()
    budget.add(root, 100)
    budget.add(root / "boot", storage.MIB, 10, margin=128 * storage.MIB)
    usage = usages[mounts[root / "boot"]]
    if fault == "bytes":
        usage.f_bavail = 0
    elif fault == "inodes":
        usage.f_favail = 10
    elif fault == "readonly":
        usage.f_flag = 1
    else:
        mount(root / "boot")
    with pytest.raises(ValueError, match="Insufficient filesystem"):
        budget.check()


def test_filesystems_without_fixed_inode_pool_are_supported(disks):
    root, mount, *_ = disks
    mount(root / "boot/efi", free=256 * storage.MIB, inodes=0, fixed_inodes=False)
    budget = storage.Capacity()
    budget.add(root / "boot/efi", 64 * storage.MIB, 100, margin=32 * storage.MIB)
    budget.check()


def test_cached_download_still_requires_full_retained_copy(disks):
    root, mount, *_ = disks
    lists = root / "lists"
    lists.mkdir()
    (lists / "signed-index").write_bytes(b"signed")
    cache = SimpleNamespace(required_download=0)

    class Cache(dict):
        required_download = cache.required_download

    packages = Cache(
        example=SimpleNamespace(candidate=SimpleNamespace(size=2 * storage.GIB))
    )
    mount(root / "archives", free=storage.GIB)
    with pytest.raises(ValueError, match="Insufficient filesystem"):
        storage.download_capacity(
            root / "archives", lists, root / "var/tmp", packages, [{"name": "example"}]
        )


def member(name, size=0, kind=tarfile.REGTYPE):
    item = tarfile.TarInfo(name)
    item.type, item.size = kind, size
    return item


@pytest.mark.parametrize(
    "destination", ["boot", "boot/efi", "usr", "var/tmp", "var/lib/dpkg", "var/log"]
)
def test_unpack_checks_real_destinations_and_hook_headroom(
    disks, monkeypatch, destination
):
    root, mount, *_ = disks
    mount(root / destination, free=8 * storage.MIB)
    monkeypatch.setattr(storage, "verified_archives", lambda *_: [root / "package.deb"])
    monkeypatch.setattr(
        storage,
        "archive_members",
        lambda _: (
            item
            for item in [
                member("./usr/lib/example.so", 20 * storage.MIB),
                member("./boot/vmlinuz-6.8.0-example", 8 * storage.MIB),
            ]
        ),
    )
    with pytest.raises(ValueError, match="Insufficient filesystem"):
        storage.unpack_capacity(root / "archives", [], root=root)


@pytest.mark.parametrize(
    "members",
    [
        [member("../../etc/passwd")],
        [member("/etc/passwd")],
        [member("./dev/raw", kind=tarfile.CHRTYPE)],
        [member("./usr/large", storage.MAX_EXPANDED + 1)],
        [member("./new", kind=tarfile.SYMTYPE), member("./new/child")],
    ],
)
def test_unsupported_archive_layout_is_rejected(disks, monkeypatch, members):
    root, *_ = disks
    monkeypatch.setattr(storage, "verified_archives", lambda *_: [root / "package.deb"])
    monkeypatch.setattr(
        storage, "archive_members", lambda _: (item for item in members)
    )
    with pytest.raises(ValueError):
        storage.unpack_capacity(root / "archives", [], root=root)


@pytest.mark.skipif(os.name != "posix", reason="Ubuntu's existing directory symlinks")
def test_usr_merge_charges_resolved_filesystem(disks):
    root, mount, *_ = disks
    mount(root / "usr", free=storage.GIB)
    (root / "lib").symlink_to(root / "usr", target_is_directory=True)
    budget = storage.Capacity()
    budget.add(root / "lib/missing", 100, 1)
    with pytest.raises(ValueError, match="Insufficient filesystem"):
        budget.check()


@pytest.mark.parametrize("fault", ["missing", "tampered", "unreviewed"])
def test_recovery_archives_must_match_exact_reviewed_checksums(tmp_path, fault):
    path = tmp_path / "reviewed.deb"
    data = b"reviewed"
    rows = [{"sha256": hashlib.sha256(data).hexdigest()}]
    if fault != "missing":
        path.write_bytes(data if fault == "unreviewed" else b"changed")
    if fault == "unreviewed":
        (tmp_path / "other.deb").write_bytes(b"unreviewed")
    with pytest.raises(ValueError):
        storage.verified_archives(tmp_path, rows)


@pytest.mark.skipif(not shutil.which("dpkg-deb"), reason="Native Debian archive reader")
def test_native_archive_inspection_reads_metadata_without_extraction(tmp_path):
    package = tmp_path / "package"
    control = package / "DEBIAN"
    control.mkdir(parents=True)
    # dpkg-deb rejects a control directory created under a restrictive umask.
    control.chmod(0o755)
    package.chmod(0o755)
    (package / "DEBIAN/control").write_text(
        "Package: vidi-storage-fixture\nVersion: 1\nArchitecture: all\n"
        "Maintainer: Local test <local@example.test>\nDescription: Capacity fixture\n"
    )
    (package / "usr/share/vidi-storage-fixture").mkdir(parents=True)
    (package / "usr/share/vidi-storage-fixture/payload").write_bytes(
        b"x" * (2 * storage.MIB)
    )
    archive = tmp_path / "fixture.deb"
    subprocess.run(
        ["dpkg-deb", "--build", "--root-owner-group", str(package), str(archive)],
        check=True,
        capture_output=True,
    )
    values = list(storage.archive_members(archive))
    payload = next(row for row in values if row.name.endswith("/payload"))
    assert payload.size == 2 * storage.MIB and stat.S_ISREG(payload.mode | stat.S_IFREG)
    assert not Path("/usr/share/vidi-storage-fixture").exists()
