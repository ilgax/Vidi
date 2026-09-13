"""Conservative capacity admission for retained Ubuntu security maintenance.

Read package tar metadata, never extract it. Account for peak unpack space on
each destination filesystem, including separate boot and temporary filesystems.
These checks reserve headroom; they cannot bound arbitrary maintainer scripts or
stop unrelated processes consuming disk after admission.
"""

import hashlib
import os
import stat
import subprocess
import tarfile
import threading
from pathlib import Path, PurePosixPath

MIB = 1024**2
GIB = 1024**3
MAX_MEMBERS = 200000
MAX_EXPANDED = 16 * GIB
MAX_ARCHIVE = 2 * GIB


class Capacity:
    def __init__(self):
        self.devices = {}

    def add(self, destination, size=0, inodes=0, *, margin=GIB):
        # Resolve existing directory symlinks (/lib -> /usr/lib on Ubuntu) but
        # not a file's final symlink, which dpkg may replace during unpack.
        path = Path(destination).resolve()
        while not path.exists():
            path = path.parent
        info, usage = path.stat(), os.statvfs(path)
        if not stat.S_ISDIR(info.st_mode) or usage.f_flag & os.ST_RDONLY:
            raise ValueError("A package destination is unavailable or read-only")
        if size < 0 or inodes < 0 or usage.f_frsize <= 0:
            raise ValueError("Package capacity evidence is invalid")
        row = self.devices.setdefault(
            info.st_dev,
            {"path": path, "bytes": 0, "inodes": 0, "margin": 0},
        )
        # Round each new file up, including empty files, directory entries and
        # temporary replacement files. Existing installed bytes remain in use.
        row["bytes"] += (
            max(inodes, (size + usage.f_frsize - 1) // usage.f_frsize) * usage.f_frsize
        )
        row["inodes"] += inodes
        row["margin"] = max(row["margin"], margin)

    def check(self):
        for device, row in self.devices.items():
            path = row["path"]
            usage = os.statvfs(path)
            if (
                path.stat().st_dev != device
                or usage.f_flag & os.ST_RDONLY
                or usage.f_bavail * usage.f_frsize < row["bytes"] + row["margin"]
                # FAT and similar filesystems have no fixed inode pool.
                or (usage.f_files and usage.f_favail < row["inodes"] + 1024)
            ):
                raise ValueError(
                    "Insufficient filesystem capacity for safe package maintenance"
                )


def download_capacity(state, lists, source, cache, rows):
    indexes = [path for path in lists.iterdir() if path.is_file()]
    if len(indexes) > 512 or any(path.is_symlink() for path in indexes):
        raise ValueError("Package index storage is unavailable")
    index_bytes = sum(path.stat().st_size for path in indexes)
    archive_bytes = sum(cache[row["name"]].candidate.size for row in rows)
    if not 0 < archive_bytes <= 8 * GIB or not 0 <= index_bytes <= 512 * MIB:
        raise ValueError("Package recovery inputs exceed the storage bound")
    budget = Capacity()
    # Full recovery copies are required even when APT has cached some downloads.
    budget.add(state, archive_bytes + index_bytes, len(rows) + len(indexes) + 16)
    budget.add(source, max(cache.required_download, 0), len(rows) + 4)
    budget.check()
    return archive_bytes + index_bytes


def archive_members(path):
    """Stream an already checksum-verified archive through Ubuntu's fixed tool."""
    with subprocess.Popen(
        ["/usr/bin/dpkg-deb", "--fsys-tarfile", str(path)],
        stdin=subprocess.DEVNULL,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    ) as process:
        # A malformed/truncated decompressor must not hold admission forever.
        timer = threading.Timer(120, process.kill)
        timer.daemon = True
        timer.start()
        try:
            with tarfile.open(fileobj=process.stdout, mode="r|") as archive:
                yield from archive
            # Drain bounded tar padding before waiting for the producer.
            if len(process.stdout.read(65537)) > 65536 or process.wait() != 0:
                raise ValueError("Package contents could not be inspected")
        finally:
            timer.cancel()
            if process.poll() is None:
                process.kill()
            process.stdout.close()
            process.wait()


def relative_name(name):
    path = PurePosixPath(name)
    if (
        path.is_absolute()
        or ".." in path.parts
        or "\\" in name
        or "\x00" in name
        or len(name) > 4096
    ):
        raise ValueError("Unsupported package destination")
    return path


def verified_archives(archives, rows):
    expected = {row["sha256"] for row in rows}
    result = {}
    for path in archives.iterdir():
        if path.name in {"lock", "partial"}:
            continue
        if (
            path.is_symlink()
            or not path.is_file()
            or not 0 < path.stat().st_size <= MAX_ARCHIVE
            or len(result) >= 300
        ):
            raise ValueError("Retained package storage is invalid")
        with path.open("rb") as handle:
            digest = hashlib.file_digest(handle, "sha256").hexdigest()
        if digest not in expected or digest in result:
            raise ValueError("Retained archives differ from the reviewed package set")
        result[digest] = path
    if set(result) != expected:
        raise ValueError("The reviewed package recovery archives are incomplete")
    return list(result.values())


def unpack_capacity(archives, rows, *, root=Path("/")):
    budget = Capacity()
    count = expanded = 0
    links, parents = set(), set()
    kernel_versions = set()
    for archive in verified_archives(archives, rows):
        members = archive_members(archive)
        try:
            for member in members:
                count += 1
                expanded += member.size
                if count > MAX_MEMBERS or expanded > MAX_EXPANDED or member.size < 0:
                    raise ValueError(
                        "Package contents exceed the capacity inspection bound"
                    )
                name = relative_name(member.name)
                if name == PurePosixPath("."):
                    continue
                if not (
                    member.isfile()
                    or member.isdir()
                    or member.issym()
                    or member.islnk()
                ):
                    raise ValueError("Unsupported package filesystem object")
                target = root / str(name)
                if member.islnk():
                    relative_name(member.linkname)
                if member.issym():
                    link = PurePosixPath(member.linkname)
                    linked_target = (
                        root / str(link).lstrip("/")
                        if link.is_absolute()
                        else target.parent / str(link)
                    )
                    if (
                        not target.is_symlink()
                        or target.resolve() != linked_target.resolve()
                    ):
                        links.add(name)
                parents.update(name.parents)
                if (
                    len(name.parts) == 2
                    and name.parts[0] == "boot"
                    and name.name.startswith("vmlinuz-")
                ):
                    kernel_versions.add(name.name.removeprefix("vmlinuz-"))
                # A mountpoint directory belongs to its own filesystem. Every
                # other entry belongs to its existing/resolved parent directory.
                destination = (
                    target if member.isdir() and target.is_dir() else target.parent
                )
                margin = 128 * MIB if name.parts[0] == "boot" else GIB
                budget.add(destination, member.size, 1, margin=margin)
        finally:
            members.close()
    if links & parents:
        raise ValueError("New package directory symlinks need separate capacity review")

    boot = root / "boot"
    initrds = list(boot.glob("initrd.img-*"))
    if len(initrds) > 64 or any(
        path.is_symlink() or not path.is_file() for path in initrds
    ):
        raise ValueError("Boot recovery capacity is unavailable")
    images = [path for path in initrds if not path.name.endswith((".bak", ".new"))]
    kernel_versions.update(path.name.removeprefix("initrd.img-") for path in images)
    largest = max([128 * MIB, *(path.stat().st_size for path in images)])
    # Hooks can rebuild existing images, and configurations may retain .bak.
    # Reserve two additional images per kernel; never reclaim installed kernels.
    budget.add(boot, 2 * largest * max(1, len(kernel_versions)), 16, margin=128 * MIB)
    efi = boot / "efi"
    if efi.is_dir():
        budget.add(efi, 64 * MIB, 32, margin=32 * MIB)
    budget.add(root / "var/lib/dpkg", 64 * MIB, 512)
    budget.add(root / "var/log", 64 * MIB, 32)
    # Initramfs construction needs temporary uncompressed staging as well as
    # boot output. Pin the native package process TMPDIR to this same location.
    budget.add(root / "var/tmp", max(GIB, 8 * largest), 4096)
    budget.add(archives, 0, 16)
    budget.check()
