"""Encrypted online management snapshots; restoration is a manual procedure."""

import argparse
import io
import json
import os
import re
import shutil
import sqlite3
import stat
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
import uuid
from contextlib import closing, contextmanager
from pathlib import Path

from cryptography.fernet import Fernet

NAME = re.compile(r"operations-[0-9]{8}T[0-9]{6}Z-[a-f0-9]{32}\.tar\.gz\.age")
MAX_DATABASE = 512 * 1024 * 1024


def backup_health(database, now):
    """Only fixed public metadata crosses the monitoring boundary."""
    details = {"name": "Management-state backup", "issues": []}
    try:
        value = json.loads(
            read_regular(Path(database).with_suffix(".backup.json"), 1024)
        )
        if (
            value.get("format") != 1
            or value.get("status") not in {"succeeded", "failed"}
            or type(value.get("attempted_at")) not in (float, int)
            or not 0 < value["attempted_at"] <= now
            or value.get("last_success_at") is not None
            and (
                type(value["last_success_at"]) not in (float, int)
                or not 0 < value["last_success_at"] <= value["attempted_at"]
            )
            or value["status"] == "succeeded"
            and value.get("last_success_at") != value["attempted_at"]
        ):
            raise ValueError("Invalid backup receipt")
        details["last_success_at"] = value.get("last_success_at")
        if value["status"] == "failed":
            details["issues"].append("management_backup_failed")
        if (
            not value.get("last_success_at")
            or now - value["last_success_at"] > 36 * 3600
        ):
            details["issues"].append("management_backup_stale")
    except (OSError, ValueError, TypeError, AttributeError):
        details["issues"] = ["management_backup_unavailable"]
    return details


def record_result(database, status):
    now = time.time()
    previous = backup_health(database, now).get("last_success_at")
    path = database.with_suffix(".backup.json")
    contents = json.dumps(
        {
            "format": 1,
            "status": status,
            "attempted_at": now,
            "last_success_at": now if status == "succeeded" else previous,
        }
    ).encode()
    descriptor, temporary = tempfile.mkstemp(prefix=".backup-receipt-", dir=path.parent)
    try:
        with os.fdopen(descriptor, "wb") as output:
            output.write(contents)
            output.flush()
            os.fsync(output.fileno())
            # The root job publishes public metadata for the unprivileged manager.
            # The management-state parent directory still restricts traversal.
            os.fchmod(output.fileno(), 0o644)
        os.replace(temporary, path)
    finally:
        Path(temporary).unlink(missing_ok=True)


def read_regular(path, limit):
    descriptor = os.open(
        path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0) | getattr(os, "O_NONBLOCK", 0)
    )
    with os.fdopen(descriptor, "rb") as source:
        info = os.fstat(source.fileno())
        if not stat.S_ISREG(info.st_mode) or info.st_size > limit:
            raise ValueError("Unsupported backup input")
        value = source.read(limit + 1)
        if len(value) > limit:
            raise ValueError("Oversized backup input")
        return value


@contextmanager
def backup_lock(directory):
    if os.name != "posix":
        raise ValueError("Management backups require the Linux management host")
    import fcntl

    descriptor = os.open(
        directory / ".backup.lock", os.O_WRONLY | os.O_CREAT | os.O_NOFOLLOW, 0o600
    )
    try:
        if not stat.S_ISREG(os.fstat(descriptor).st_mode):
            raise ValueError("Unsupported backup lock")
        fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
        yield
    finally:
        os.close(descriptor)


def snapshot(database, destination, key):
    before = database.lstat()
    if not stat.S_ISREG(before.st_mode) or before.st_size > MAX_DATABASE:
        raise ValueError("Unsupported management database")
    deadline = time.monotonic() + 30

    def progress(_status, _remaining, total):
        if time.monotonic() > deadline or total * page_size > MAX_DATABASE:
            raise ValueError("Management snapshot exceeded its limits")

    fd = os.open(destination, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
    os.close(fd)
    with closing(
        sqlite3.connect(database.as_uri() + "?mode=ro", uri=True, timeout=5)
    ) as source:
        page_size = source.execute("PRAGMA page_size").fetchone()[0]
        if source.execute("PRAGMA page_count").fetchone()[0] * page_size > MAX_DATABASE:
            raise ValueError("Management snapshot is too large")
        with closing(sqlite3.connect(destination)) as target:
            source.backup(target, pages=256, progress=progress, sleep=0.05)
            if target.execute("PRAGMA quick_check").fetchall() != [("ok",)]:
                raise ValueError("Management snapshot integrity failed")
            if target.execute("PRAGMA foreign_key_check").fetchone() is not None:
                raise ValueError("Management snapshot references are invalid")
            if not target.execute("SELECT 1 FROM operators LIMIT 1").fetchone():
                raise ValueError("Management has not been provisioned")
            cipher = Fernet(key)
            for (value,) in target.execute("SELECT value FROM secrets"):
                cipher.decrypt(value.encode())
    after = database.lstat()
    if (before.st_dev, before.st_ino) != (after.st_dev, after.st_ino):
        raise ValueError("Management database was replaced during backup")


def clean_interrupted_snapshots(directory):
    # The exclusive backup lock proves there is no live owner. Delete only the
    # known private workspace shape; never recurse or follow links/mounts.
    for workspace in directory.iterdir():
        if not re.fullmatch(r"\.snapshot-[a-z0-9_]{8}", workspace.name):
            continue
        info = workspace.lstat()
        if (
            not stat.S_ISDIR(info.st_mode)
            or info.st_mode & 0o077
            or workspace.is_mount()
        ):
            raise ValueError("Unrecognized interrupted backup workspace")
        files = list(workspace.iterdir())
        if any(
            path.name
            not in {
                "operations.sqlite",
                "operations.sqlite-wal",
                "operations.sqlite-shm",
                "archive.age",
            }
            or not stat.S_ISREG(path.lstat().st_mode)
            or path.lstat().st_dev != info.st_dev
            for path in files
        ):
            raise ValueError("Unrecognized interrupted backup workspace")
        for path in files:
            path.unlink()
        workspace.rmdir()


def encrypt(snapshot_path, key, configuration, recipient, output, *, age="age"):
    errors = []
    with output.open("xb") as encrypted:
        os.chmod(output, 0o600)
        child = subprocess.Popen(
            [age, "--encrypt", "--recipient", recipient],
            stdin=subprocess.PIPE,
            stdout=encrypted,
            stderr=subprocess.DEVNULL,
        )

        def archive():
            try:
                with (
                    child.stdin,
                    tarfile.open(fileobj=child.stdin, mode="w|gz") as target,
                ):
                    for name, contents in [
                        ("operations.key", key),
                        ("operations.env", configuration),
                    ]:
                        info = tarfile.TarInfo(name)
                        info.mode, info.size = 0o600, len(contents)
                        target.addfile(info, io.BytesIO(contents))
                    with snapshot_path.open("rb") as source:
                        info = tarfile.TarInfo("operations.sqlite")
                        info.mode, info.size = 0o600, snapshot_path.stat().st_size
                        target.addfile(info, source)
            except Exception as error:  # noqa: BLE001 -- propagated without private exception text.
                errors.append(error)

        writer = threading.Thread(target=archive, daemon=True)
        writer.start()
        try:
            status = child.wait(timeout=120)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()
            raise ValueError("Management backup encryption timed out") from None
        finally:
            writer.join(timeout=5)
        if status or errors or writer.is_alive():
            raise ValueError("Management backup encryption failed")
        encrypted.flush()
        os.fsync(encrypted.fileno())
    if output.stat().st_size < 100:
        raise ValueError("Management backup encryption produced no archive")


def create_backup(database, configuration, recipient_file, directory, *, age="age"):
    database = Path(database).absolute()
    directory = Path(directory).absolute()
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    info = directory.lstat()
    if not stat.S_ISDIR(info.st_mode) or info.st_mode & 0o077:
        raise ValueError("Management backup directory must allow owner access only")
    with backup_lock(directory):
        try:
            destination = create_locked_backup(
                database, configuration, recipient_file, directory, age=age
            )
        except Exception:
            record_result(database, "failed")
            raise
        record_result(database, "succeeded")
        return destination


def create_locked_backup(database, configuration, recipient_file, directory, *, age):
    clean_interrupted_snapshots(directory)
    key_path = database.with_suffix(".key")
    key = read_regular(key_path, 128)
    config = read_regular(configuration, 65536)
    recipient = read_regular(recipient_file, 128).decode("ascii").strip()
    if not re.fullmatch(r"age1[a-z0-9]{58}", recipient):
        raise ValueError("A single native age recipient is required")
    if shutil.disk_usage(directory).free < 2 * MAX_DATABASE + 256 * 1024 * 1024:
        raise ValueError("Insufficient space for a management backup")
    with tempfile.TemporaryDirectory(prefix=".snapshot-", dir=directory) as temporary:
        source = Path(temporary) / "operations.sqlite"
        snapshot(database, source, key)
        if key != read_regular(key_path, 128) or config != read_regular(
            configuration, 65536
        ):
            raise ValueError("Management backup inputs changed")
        encrypted = Path(temporary) / "archive.age"
        encrypt(source, key, config, recipient, encrypted, age=age)
        name = (
            time.strftime("operations-%Y%m%dT%H%M%SZ-", time.gmtime())
            + uuid.uuid4().hex
            + ".tar.gz.age"
        )
        destination = directory / name
        # Publish a completed encrypted file without overwriting any archive.
        os.link(encrypted, destination)
        descriptor = os.open(directory, os.O_RDONLY | os.O_DIRECTORY)
        try:
            os.fsync(descriptor)
        finally:
            os.close(descriptor)
    retain_archives(directory, destination)
    return destination


def retain_archives(directory, destination):
    previous = sorted(
        (
            path
            for path in directory.iterdir()
            if path != destination
            and NAME.fullmatch(path.name)
            and stat.S_ISREG(path.lstat().st_mode)
        ),
        key=lambda path: (path.stat().st_mtime_ns, path.name),
        reverse=True,
    )
    for old in previous[13:]:
        old.unlink()


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument(
        "--database",
        type=Path,
        default=os.environ.get(
            "OPS_DATABASE", "/var/lib/vidi-operations/operations.sqlite"
        ),
    )
    parser.add_argument(
        "--configuration", type=Path, default=Path("/etc/vidi/operations.env")
    )
    parser.add_argument(
        "--recipient-file",
        type=Path,
        default=Path("/etc/vidi/operations-backup.recipient"),
    )
    parser.add_argument(
        "--directory", type=Path, default=Path("/var/lib/vidi-operations-backups")
    )
    args = parser.parse_args()
    try:
        output = create_backup(
            args.database, args.configuration, args.recipient_file, args.directory
        )
    except Exception:  # noqa: BLE001 -- no private paths, database or key errors in journal.
        print(
            "Management backup failed; check local backup inputs, permissions, disk space and age installation",
            file=sys.stderr,
        )
        return 1
    print("Encrypted management backup completed: " + output.name)
    return 0


if __name__ == "__main__":
    sys.exit(main())
