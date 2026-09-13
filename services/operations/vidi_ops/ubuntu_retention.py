"""Bounded cleanup of package inputs after proven local service recovery.

An installed package receipt alone never authorizes deletion. A separate durable
closure binds the host's completed recovery and the exact package receipt. Keep
all unfinished/ambiguous inputs, seven days of closures and the two latest
successful package installations. The executor holds the shared host lock.
"""

import hashlib
import json
import math
import os
import re
import stat
import time
from pathlib import Path

if __package__:
    from . import ubuntu_packages as packages
else:
    import ubuntu_packages as packages

IDENTITY = re.compile(r"[a-f0-9]{32}\Z")
DIGEST = re.compile(r"[a-f0-9]{64}\Z")
MAX_BYTES = 16 * 1024**3
MAX_SNAPSHOTS = 64
MIN_AGE = 7 * 86400


def read_json(path, limit):
    if path.is_symlink() or not path.is_file() or path.stat().st_size > limit:
        raise ValueError("Package recovery storage evidence is unavailable")
    return json.loads(path.read_bytes())


def closure(path):
    value = read_json(path, 1024)
    if (
        not isinstance(value, dict)
        or set(value)
        != {"format", "id", "fingerprint", "completed", "installed", "receipt"}
        or type(value["format"]) is not int
        or value["format"] != 1
        or not isinstance(value["id"], str)
        or not IDENTITY.fullmatch(value["id"])
        or path.name != value["id"] + ".closed"
        or not isinstance(value["fingerprint"], str)
        or not DIGEST.fullmatch(value["fingerprint"])
        or type(value["completed"]) not in {int, float}
        or not math.isfinite(value["completed"])
        or value["completed"] <= 0
        or type(value["installed"]) is not bool
        or (
            value["receipt"] is not None
            and (
                not isinstance(value["receipt"], str)
                or not DIGEST.fullmatch(value["receipt"])
            )
        )
        or (value["installed"] and value["receipt"] is None)
    ):
        raise ValueError("Invalid package recovery closure")
    return value


def close(state, identity, fingerprint, read_record):
    host = read_json(state.parent / "host-maintenance.json", 16384)
    if (
        not isinstance(host, dict)
        or host.get("id") != identity
        or host.get("package_fingerprint") != fingerprint
        or host.get("kind") != "security_updates"
        or host.get("stage") != "ready"
        or type(host.get("package_started")) is not bool
        or type(host.get("local_completed_at")) not in {int, float}
        or not math.isfinite(host["local_completed_at"])
        or host["local_completed_at"] <= 0
    ):
        raise ValueError("Local host recovery must finish before package cleanup")
    path = state / (identity + ".json")
    checksum = None
    if path.exists() or path.is_symlink():
        record = read_record(path)
        if (
            record["id"] != identity
            or record["fingerprint"] != fingerprint
            or record["stage"]
            != ("installed" if host["package_started"] else "prepared")
        ):
            raise ValueError("Unfinished package inputs must be retained")
        checksum = hashlib.sha256(path.read_bytes()).hexdigest()
    elif host["package_started"]:
        raise ValueError("Installed package evidence is missing")
    marker = state / (identity + ".closed")
    value = {
        "format": 1,
        "id": identity,
        "fingerprint": fingerprint,
        "completed": host["local_completed_at"],
        "installed": host["package_started"],
        "receipt": checksum,
    }
    if marker.exists() or marker.is_symlink():
        if closure(marker) != value:
            raise ValueError("Package recovery closure changed")
    else:
        packages.write_index_receipt(marker, value)
    prune(state, identity)
    return {
        "format": 1,
        "id": identity,
        "fingerprint": fingerprint,
        "retention": "applied",
    }


def walk_directory(descriptor, device, *, remove=False, depth=0, remaining=None):
    """Use directory descriptors, no-follow opens and same-filesystem checks."""
    remaining = [50000] if remaining is None else remaining
    if depth > 5 or os.fstat(descriptor).st_dev != device:
        raise ValueError("Package recovery storage crosses its cleanup boundary")
    size = 0
    entries = os.listdir(descriptor)
    if len(entries) > remaining[0]:
        raise ValueError("Package recovery storage exceeds the entry bound")
    for name in entries:
        remaining[0] -= 1
        if remaining[0] < 0:
            raise ValueError("Package recovery storage exceeds the entry bound")
        info = os.stat(name, dir_fd=descriptor, follow_symlinks=False)
        if info.st_dev != device:
            raise ValueError("Package recovery storage crosses a filesystem")
        if stat.S_ISDIR(info.st_mode):
            child = os.open(
                name, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=descriptor
            )
            try:
                actual = os.fstat(child)
                if (actual.st_dev, actual.st_ino) != (info.st_dev, info.st_ino):
                    raise ValueError("Package recovery directory changed")
                size += walk_directory(
                    child, device, remove=remove, depth=depth + 1, remaining=remaining
                )
            finally:
                os.close(child)
            if remove:
                os.rmdir(name, dir_fd=descriptor)
        elif stat.S_ISREG(info.st_mode):
            size += max(info.st_size, info.st_blocks * 512)
            if remove:
                os.unlink(name, dir_fd=descriptor)
        else:
            raise ValueError("Package recovery storage contains an unsupported object")
    if remove:
        os.fsync(descriptor)
    return size


def reject_nested_mounts(state):
    # st_dev alone cannot distinguish a bind mount of the same filesystem.
    # Root-owned mount changes remain outside the shared lock; reject existing
    # nested mounts explicitly and recheck device identities during traversal.
    content = Path("/proc/self/mountinfo").read_text()
    if len(content) > 2 * 1024**2:
        raise ValueError("Package recovery mount inventory is unavailable")
    target = state.resolve(strict=True)
    for line in content.splitlines():
        fields = line.split()
        if len(fields) < 10:
            raise ValueError("Package recovery mount inventory is invalid")
        mount = Path(
            re.sub(
                r"\\(040|011|012|134)", lambda match: chr(int(match[1], 8)), fields[4]
            )
        )
        if target in mount.parents:
            raise ValueError("Package recovery storage contains a nested mount")


def prune(state, current, *, now=None):
    if not IDENTITY.fullmatch(current):
        raise ValueError("Invalid current maintenance identity")
    now = time.time() if now is None else now
    reject_nested_mounts(state)
    entries = list(state.iterdir())
    if len(entries) > 1024:
        raise ValueError("Package recovery storage exceeds the receipt bound")
    closed = [closure(path) for path in entries if path.suffix == ".closed"]
    recent_successes = {
        value["id"]
        for value in sorted(
            (value for value in closed if value["installed"]),
            key=lambda value: (value["completed"], value["id"]),
            reverse=True,
        )[:2]
    }
    descriptor = os.open(state, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        device = os.fstat(descriptor).st_dev
        for value in closed:
            identity = value["id"]
            if (
                identity == current
                or identity in recent_successes
                or now - value["completed"] < MIN_AGE
            ):
                continue
            receipt = state / (identity + ".json")
            if receipt.exists() or receipt.is_symlink():
                read_json(receipt, 120000)
                if hashlib.sha256(receipt.read_bytes()).hexdigest() != value["receipt"]:
                    raise ValueError("Closed package recovery evidence changed")
            data = identity + ".data"
            try:
                child = os.open(
                    data,
                    os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW,
                    dir_fd=descriptor,
                )
            except FileNotFoundError:
                child = None  # Resume cleanup after a lost acknowledgement.
            if child is not None:
                try:
                    walk_directory(child, device)  # Validate the whole tree first.
                    walk_directory(child, device, remove=True)
                finally:
                    os.close(child)
                os.rmdir(data, dir_fd=descriptor)
                os.fsync(descriptor)
            try:
                os.unlink(identity + ".json", dir_fd=descriptor)
            except FileNotFoundError:
                pass
            os.fsync(descriptor)
            # Delete authorization last so interruption can safely resume.
            os.unlink(identity + ".closed", dir_fd=descriptor)
            os.fsync(descriptor)
    finally:
        os.close(descriptor)


def reserve(state, incoming):
    reject_nested_mounts(state)
    descriptor = os.open(state, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        used = walk_directory(descriptor, os.fstat(descriptor).st_dev)
        snapshots = sum(name.endswith(".data") for name in os.listdir(descriptor))
    finally:
        os.close(descriptor)
    if incoming < 0 or used + incoming > MAX_BYTES or snapshots > MAX_SNAPSHOTS:
        raise ValueError("Retained package inputs exceed the recovery storage limit")
