#!/usr/bin/env python3
"""Bounded Operations artifact. Transport must supply the trusted archive digest."""

import argparse
import hashlib
import io
import json
import os
import re
import subprocess
import tarfile
import tempfile
from pathlib import Path, PurePosixPath

TAG = re.compile(r"v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\Z")
COMMIT = re.compile(r"[a-f0-9]{40}\Z")
MAX_FILE = 16 * 1024 * 1024
MAX_ARCHIVE = 64 * 1024 * 1024
MAX_ENTRIES = 1024
FIXED = {
    "services/operations/requirements.txt",
    "deploy/install-operations.sh",
    "deploy/operations/release-bundle.py",
    "deploy/systemd/vidi-operations-backup.service",
    "deploy/systemd/vidi-operations-backup.timer",
    "deploy/systemd/vidi-operations.service",
    "deploy/systemd/vidi-operations-executor.service",
    *{
        f"deploy/systemd/{name}.{ext}"
        for name in (
            "vidi-backup",
            "vidi-backup-request",
            "vidi-backup-watchdog",
            "vidi-backup-verify",
        )
        for ext in ("service", "timer")
    },
}
REQUIRED = FIXED | {
    "dashboard/dist/index.html",
    "services/operations/vidi_ops/__init__.py",
    "services/operations/vidi_ops/server.py",
    "services/operations/vidi_ops/executor.py",
    "services/operations/vidi_ops/operations_release.py",
}


def sha(data):
    return hashlib.sha256(data).hexdigest()


def encoded(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":")).encode()


def allowed(name):
    path = PurePosixPath(name)
    if (
        str(path) != name
        or path.is_absolute()
        or ".." in path.parts
        or not re.fullmatch(r"[A-Za-z0-9_./-]+", name)
    ):
        return False
    return (
        name in FIXED
        or bool(re.fullmatch(r"services/operations/vidi_ops/[a-z_]+\.py", name))
        or (
            name.startswith("dashboard/dist/")
            and path.suffix
            in {
                ".html",
                ".js",
                ".css",
                ".svg",
                ".png",
                ".ico",
                ".woff",
                ".woff2",
                ".webp",
                ".json",
                ".txt",
            }
        )
    )


def identity(release, commit):
    if not TAG.fullmatch(release) or not COMMIT.fullmatch(commit):
        raise ValueError("Invalid Operations release identity")


def pack(source, output, release, commit):
    identity(release, commit)

    def git(*args):
        return subprocess.check_output(["git", "-C", str(source), *args])

    if git("rev-parse", f"refs/tags/{release}^{{commit}}").decode().strip() != commit:
        raise ValueError("Tag does not identify the expected release commit")
    files = {}
    # Read reviewed source bytes directly from Git, never a dirty checkout.
    for entry in git("ls-tree", "-rz", commit).split(b"\0"):
        if not entry:
            continue
        meta, raw_name = entry.split(b"\t", 1)
        name = raw_name.decode()
        if allowed(name) and not name.startswith("dashboard/dist/"):
            mode, kind, blob = meta.split()
            if kind != b"blob" or mode not in {b"100644", b"100755"}:
                raise ValueError("Unsupported source entry")
            if int(git("cat-file", "-s", blob.decode())) > MAX_FILE:
                raise ValueError("Oversized reviewed source file")
            files[name] = git("cat-file", "blob", blob.decode())
            if sum(map(len, files.values())) > MAX_ARCHIVE // 2:
                raise ValueError("Operations inputs exceed archive budget")
    dashboard = source / "dashboard/dist"
    if dashboard.is_symlink():
        raise ValueError("Dashboard must not be a link")
    for path in dashboard.rglob("*"):
        if path.is_symlink() or not (path.is_file() or path.is_dir()):
            raise ValueError("Unsupported dashboard entry")
        if path.is_file():
            name = path.relative_to(source).as_posix()
            if not allowed(name) or path.stat().st_size > MAX_FILE:
                raise ValueError("Unsupported dashboard file")
            files[name] = path.read_bytes()
            if (
                len(files) > MAX_ENTRIES
                or sum(map(len, files.values())) > MAX_ARCHIVE // 2
            ):
                raise ValueError("Operations inputs exceed archive budget")
    if (
        not REQUIRED <= files.keys()
        or len(files) > MAX_ENTRIES
        or any(len(data) > MAX_FILE for data in files.values())
    ):
        raise ValueError("Incomplete or oversized Operations inputs")
    manifest = {
        "format": 1,
        "release": release,
        "commit": commit,
        "files": {name: sha(data) for name, data in sorted(files.items())},
    }
    output.parent.mkdir(parents=True, exist_ok=True)
    with tarfile.open(output, "w", format=tarfile.USTAR_FORMAT) as archive:
        for name, data in sorted({**files, "manifest.json": encoded(manifest)}.items()):
            info = tarfile.TarInfo(name)
            info.size, info.mode = len(data), 0o644
            archive.addfile(info, io.BytesIO(data))
    digest = sha(output.read_bytes())
    verify(output, digest, release, commit)
    return digest


def unique_pairs(pairs):
    result = {}
    for key, value in pairs:
        if key in result:
            raise ValueError("Duplicate manifest key")
        result[key] = value
    return result


def verify(path, digest, release, commit):
    identity(release, commit)
    if not re.fullmatch(r"[a-f0-9]{64}", digest):
        raise ValueError("Invalid archive digest")
    with path.open("rb") as handle:
        data = handle.read(MAX_ARCHIVE + 1)
    if len(data) > MAX_ARCHIVE or sha(data) != digest:
        raise ValueError("Operations archive checksum mismatch")
    files = {}
    with tarfile.open(fileobj=io.BytesIO(data), mode="r:") as archive:
        for entry in archive:
            if (
                entry.name in files
                or len(files) >= MAX_ENTRIES + 1
                or not (entry.name == "manifest.json" or allowed(entry.name))
                or not entry.isfile()
                or entry.size < 0
                or entry.size > MAX_FILE
                or entry.mode != 0o644
                or entry.uid
                or entry.gid
                or entry.mtime
                or entry.pax_headers
            ):
                raise ValueError("Unsupported Operations archive entry")
            files[entry.name] = archive.extractfile(entry).read(MAX_FILE + 1)
    manifest_bytes = files.pop("manifest.json")
    manifest = json.loads(manifest_bytes, object_pairs_hook=unique_pairs)
    expected = {
        "format": 1,
        "release": release,
        "commit": commit,
        "files": {name: sha(value) for name, value in sorted(files.items())},
    }
    if (
        manifest != expected
        or manifest_bytes != encoded(expected)
        or not REQUIRED <= files.keys()
    ):
        raise ValueError("Operations manifest mismatch")
    # Enforce canonical archive encoding, rejecting hidden/trailing/extension entries.
    canonical = io.BytesIO()
    with tarfile.open(
        fileobj=canonical, mode="w", format=tarfile.USTAR_FORMAT
    ) as archive:
        for name, value in sorted({**files, "manifest.json": manifest_bytes}.items()):
            entry = tarfile.TarInfo(name)
            entry.size, entry.mode = len(value), 0o644
            archive.addfile(entry, io.BytesIO(value))
    if canonical.getvalue() != data:
        raise ValueError("Noncanonical Operations archive")
    return manifest, files


def unpack(path, digest, release, commit, destination):
    manifest, files = verify(path, digest, release, commit)
    if destination.exists() or destination.is_symlink():
        raise ValueError("Extraction destination already exists")
    destination.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
    with tempfile.TemporaryDirectory(
        prefix=".operations-", dir=destination.parent
    ) as temporary:
        root = Path(temporary) / "release"
        root.mkdir(mode=0o755)
        for name, data in {**files, "manifest.json": encoded(manifest)}.items():
            target = root / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
            target.chmod(0o644)
        for directory, _, _ in os.walk(root):
            Path(directory).chmod(0o755)
        os.rename(root, destination)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("command", choices=("pack", "verify", "unpack"))
    parser.add_argument("--release", required=True)
    parser.add_argument("--commit", required=True)
    parser.add_argument("--source", type=Path, default=Path("."))
    parser.add_argument("--archive", type=Path, required=True)
    parser.add_argument("--digest")
    parser.add_argument("--destination", type=Path)
    args = parser.parse_args()
    if args.command == "pack":
        print(pack(args.source, args.archive, args.release, args.commit))
    elif args.command == "verify":
        verify(args.archive, args.digest, args.release, args.commit)
    else:
        unpack(args.archive, args.digest, args.release, args.commit, args.destination)


if __name__ == "__main__":
    try:
        main()
    except (
        ValueError,
        TypeError,
        KeyError,
        OSError,
        tarfile.TarError,
        subprocess.CalledProcessError,
    ):
        raise SystemExit("Operations bundle rejected") from None
