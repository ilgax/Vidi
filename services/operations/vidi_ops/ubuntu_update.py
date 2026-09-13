"""Durable, exact-plan Ubuntu package installation using system Python.

The executor owns admission, backup, draining and reboot. This helper owns the
APT/dpkg locks, retained package inputs, native installation and package recovery.
Only bounded public receipts leave the process; no raw package-tool output does.
"""

import argparse
import hashlib
import json
import os
import re
import shutil
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager, redirect_stdout
from pathlib import Path

if __package__:
    from . import ubuntu_packages as packages
    from . import ubuntu_retention as retention
    from . import ubuntu_storage as storage
else:
    import ubuntu_packages as packages
    import ubuntu_retention as retention
    import ubuntu_storage as storage

IDENTITY = re.compile(r"[a-f0-9]{32}\Z")
SHA256 = re.compile(r"[a-f0-9]{64}\Z")
DEFAULT_STATE = Path("/var/lib/vidi-operations-executor")
DPKG_STATUS = Path("/var/lib/dpkg/status")


def read_record(path):
    if path.is_symlink() or not path.is_file() or path.stat().st_size > 120000:
        raise ValueError("Package maintenance receipt is unavailable")
    result = json.loads(path.read_bytes())
    required = {
        "format",
        "id",
        "fingerprint",
        "created",
        "updated",
        "stage",
        "packages",
        "baseline",
        "other_packages",
        "indexes",
        "sources",
    }
    if (
        not isinstance(result, dict)
        or set(result) != required
        or result["format"] != 1
        or not IDENTITY.fullmatch(result["id"])
        or not SHA256.fullmatch(result["fingerprint"])
        or result["stage"]
        not in {"prepared", "installing", "installed", "recovery_required"}
        or not 0 < len(result["packages"]) <= packages.MAX_PACKAGES
        or any(
            not SHA256.fullmatch(result[key])
            for key in ("baseline", "other_packages", "indexes", "sources")
        )
    ):
        raise ValueError("Invalid package maintenance receipt")
    names = set()
    for row in result["packages"]:
        if (
            not isinstance(row, dict)
            or set(row) != {"name", "installed", "candidate", "sha256", "security"}
            or not packages.PACKAGE_NAME.fullmatch(row["name"])
            or len(row["name"]) > 160
            or row["name"] in names
            or not packages.VERSION.fullmatch(row["candidate"])
            or (
                row["installed"] is not None
                and not packages.VERSION.fullmatch(row["installed"])
            )
            or not SHA256.fullmatch(row["sha256"])
            or type(row["security"]) is not bool
        ):
            raise ValueError("Invalid retained package identity")
        names.add(row["name"])
    packages.encoded(result)  # Reject non-finite receipt fields before any mutation.
    if any(
        type(result[key]) not in {float, int} or result[key] < 0
        for key in ("created", "updated")
    ):
        raise ValueError("Invalid package maintenance time")
    return result


def save(path, record, stage):
    record.update(stage=stage, updated=time.time())
    packages.write_index_receipt(path, record)


def public_record(record):
    return {
        "format": 1,
        "id": record["id"],
        "fingerprint": record["fingerprint"],
        "stage": record["stage"],
        "count": len(record["packages"]),
        "updated": record["updated"],
        "reboot_required": Path("/var/run/reboot-required").exists(),
    }


def hash_status():
    return packages.private_digest([DPKG_STATUS])


def other_packages(cache, selected):
    # Triggers may change current_state for an existing dependency. Version,
    # selection and error state outside the reviewed set must remain unchanged.
    return hashlib.sha256(
        packages.encoded(
            sorted(
                [
                    package.name,
                    package.installed.version if package.installed else None,
                    package._pkg.selected_state,
                    package._pkg.inst_state,
                ]
                for package in cache
                if package.name not in selected
                and (package.is_installed or package._pkg.current_state != 0)
            )
        ).encode()
    ).hexdigest()


def repository_digest():
    paths = list((packages.SOURCES / "sources.list.d").glob("*.list")) + list(
        (packages.SOURCES / "sources.list.d").glob("*.sources")
    )
    main = packages.SOURCES / "sources.list"
    if main.exists() or main.is_symlink():
        paths.append(main)
    return packages.private_digest(paths)


def snapshot_indexes(target):
    target.mkdir(mode=0o700)
    (target / "partial").mkdir(mode=0o700)
    for path in packages.LISTS.iterdir():
        if path.name in {"lock", "partial", "auxfiles"}:
            continue
        if path.is_symlink() or not path.is_file():
            raise ValueError("Invalid package index snapshot")
        shutil.copyfile(path, target / path.name)
    # All immutable inputs must reach disk before the prepared receipt does.
    for path in target.iterdir():
        if path.is_file():
            with path.open("rb") as handle:
                os.fsync(handle.fileno())
    sync_directory(target)
    sync_directory(target.parent)


def sync_directory(path):
    descriptor = os.open(path, os.O_RDONLY)
    try:
        os.fsync(descriptor)
    finally:
        os.close(descriptor)


def snapshot_digest(target):
    # Digest contents and basenames so the source/snapshot directory prefix is irrelevant.
    result = hashlib.sha256()
    for path in sorted(target.iterdir()):
        if path.name in {"lock", "partial", "auxfiles"}:
            continue
        if path.is_symlink() or not path.is_file():
            raise ValueError("Invalid retained package index")
        result.update(packages.encoded(path.name).encode())
        with path.open("rb") as handle:
            result.update(hashlib.file_digest(handle, "sha256").digest())
    return result.hexdigest()


def verify_downloads(native, cache, rows, archives, *, source=None):
    source = archives if source is None else source
    fetcher = native.apt_pkg.Acquire(native.apt.progress.base.AcquireProgress())
    cache.fetch_archives(fetcher=fetcher, allow_unauthenticated=False)
    expected = {row["sha256"] for row in rows}
    received = set()
    for item in fetcher.items:
        path = Path(item.destfile)
        if (
            not item.complete
            or not item.is_trusted
            or path.parent != source
            or path.is_symlink()
            or not path.is_file()
        ):
            raise ValueError("Verified package downloads are unavailable")
        with path.open("rb") as handle:
            checksum = hashlib.file_digest(handle, "sha256").hexdigest()
            os.fsync(handle.fileno())
        if checksum not in expected or native.conffile_prompt(str(path)):
            raise ValueError(
                "A package checksum or configuration-file conflict needs review"
            )
        if source != archives:
            retained = archives / path.name
            if retained.exists() or retained.is_symlink():
                raise ValueError("A retained package already exists")
            shutil.copyfile(path, retained)
            with retained.open("rb") as handle:
                if hashlib.file_digest(handle, "sha256").hexdigest() != checksum:
                    raise ValueError(
                        "A package changed while retaining its recovery copy"
                    )
                os.fsync(handle.fileno())
        received.add(checksum)
    if received != expected:
        raise ValueError("The retained downloads do not match the reviewed package set")
    sync_directory(archives)
    sync_directory(archives.parent)


def prepare(state, identity, expected):
    if (state / f"{identity}.closed").exists() or (
        state / f"{identity}.closed"
    ).is_symlink():
        raise ValueError("Completed host maintenance cannot start package work again")
    path = state / f"{identity}.json"
    if path.exists() or path.is_symlink():
        record = read_record(path)
        if record["id"] != identity or record["fingerprint"] != expected:
            raise ValueError("Package maintenance identity belongs to another plan")
        return public_record(record)
    with packages.locked_plan(state.parent / "security-index.json") as (
        native,
        cache,
        report,
    ):
        if (
            report["fingerprint"] != expected
            or report["index_freshness"] != "fresh"
            or not report["count"]
        ):
            raise ValueError("The reviewed package plan is no longer current")
        retention.prune(state, identity)
        data = state / f"{identity}.data"
        data.mkdir(
            mode=0o700
        )  # Interrupted preparation needs a new review and identity.
        archives = data / "archives"
        archives.mkdir(mode=0o700)
        (archives / "partial").mkdir(mode=0o700)
        incoming = storage.download_capacity(
            state,
            packages.LISTS,
            Path(native.apt_pkg.config.find_dir("Dir::Cache::archives")),
            cache,
            report["packages"],
        )
        retention.reserve(state, incoming)
        snapshot_indexes(data / "lists")
        indexes = snapshot_digest(data / "lists")
        if indexes != snapshot_digest(packages.LISTS):
            raise ValueError("Package indexes changed during retention")
        # Fetch through APT's normal sandbox-accessible archive directory, then
        # retain verified copies in protected state before publishing a receipt.
        verify_downloads(
            native,
            cache,
            report["packages"],
            archives,
            source=Path(native.apt_pkg.config.find_dir("Dir::Cache::archives")),
        )
        storage.unpack_capacity(archives, report["packages"])
        record = {
            "format": 1,
            "id": identity,
            "fingerprint": expected,
            "created": time.time(),
            "updated": time.time(),
            "stage": "prepared",
            "packages": report["packages"],
            "baseline": hash_status(),
            "other_packages": other_packages(
                cache, {row["name"] for row in report["packages"]}
            ),
            "indexes": indexes,
            "sources": repository_digest(),
        }
        save(path, record, "prepared")
        return public_record(record)


def validate_journal(native, record, data):
    """Validate dpkg's journal as a merged read-only view before native replay."""
    status = DPKG_STATUS
    updates = status.parent / "updates"
    journal = sorted(
        path for path in updates.iterdir() if re.fullmatch(r"[0-9]+", path.name)
    )
    if (
        not journal
        or len(journal) > 1024
        or any(
            path.is_symlink() or not path.is_file() or path.stat().st_size > 1024 * 1024
            for path in journal
        )
        or sum(path.stat().st_size for path in [status, *journal]) > 32 * 1024 * 1024
    ):
        raise ValueError("The package journal exceeds reviewed recovery bounds")
    records = {}
    for path in [status, *journal]:
        with path.open("rb") as handle:
            for section in native.apt_pkg.TagFile(handle):
                name, architecture = (
                    section.get("Package"),
                    section.get("Architecture", ""),
                )
                if not name or not packages.PACKAGE_NAME.fullmatch(name):
                    raise ValueError("Invalid package journal identity")
                records[(name, architecture)] = str(section).rstrip() + "\n\n"
    descriptor, temporary = tempfile.mkstemp(prefix="journal-review-", dir=data)
    try:
        with os.fdopen(descriptor, "w") as handle:
            handle.write("".join(records.values()))
        # libapt retains its first status-file object within a process even
        # after Configuration changes. Isolate this read-only merged view so
        # installation cannot accidentally reuse a deleted review file.
        pid = os.fork()
        if pid == 0:
            try:
                with open(os.devnull, "r+b") as handle:
                    for output in (0, 1, 2):
                        os.dup2(handle.fileno(), output)
                config = native.apt_pkg.config
                config.set("Dir::State::status", temporary)
                config.set("Dir::Cache::pkgcache", "")
                config.set("Dir::Cache::srcpkgcache", "")
                cache = native.UnattendedUpgradesCache(rootdir=None)
                validate_journal_cache(native, cache, record)
                cache.close()
            except Exception:  # noqa: BLE001 - only the bounded verdict crosses processes.
                os._exit(1)
            os._exit(0)
        _child, verdict = os.waitpid(pid, 0)
        if not os.WIFEXITED(verdict) or os.WEXITSTATUS(verdict) != 0:
            raise ValueError("Package journal includes unreviewed or invalid changes")
    finally:
        os.unlink(temporary)


def validate_journal_cache(native, cache, record):
    selected = {row["name"] for row in record["packages"]}
    if other_packages(cache, selected) != record["other_packages"] or any(
        package.name not in selected
        and package._pkg.current_state not in {0, 5, 6, 7, 8}
        for package in cache
    ):
        raise ValueError("Package journal includes unrelated maintenance")
    for row in record["packages"]:
        package = cache[row["name"]]
        version = package.installed.version if package.installed else None
        if (
            version not in {row["installed"], row["candidate"]}
            or package._pkg.selected_state == native.apt_pkg.SELSTATE_HOLD
        ):
            raise ValueError("Package journal changed a reviewed package")


def recover_journal(native, record, data, before_repair):
    # APT's SystemLock deliberately refuses a dirty dpkg journal. Acquire the
    # same frontend/backend file locks for read-only validation, then release
    # only the backend lock for dpkg's native replay. Do not remove lock files.
    frontend, backend = (
        DPKG_STATUS.parent / name for name in ("lock-frontend", "lock")
    )
    if frontend.is_symlink() or backend.is_symlink():
        raise ValueError("Invalid package recovery lock")
    with native.apt_pkg.FileLock(str(frontend)):
        with native.apt_pkg.FileLock(str(backend)):
            if not native.is_dpkg_journal_dirty():
                return
            validate_journal(native, record, data)
            storage.unpack_capacity(data / "archives", record["packages"])
            before_repair()
        # Let dpkg replay its own journal. Never edit its real status database.
        subprocess.run(
            [
                "/usr/bin/dpkg",
                "--force-confdef",
                "--force-confold",
                "--configure",
                "--pending",
            ],
            stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.DEVNULL,
            env=dict(
                os.environ,
                DEBIAN_FRONTEND="noninteractive",
                APT_LISTCHANGES_FRONTEND="none",
                DPKG_FRONTEND_LOCKED="1",
                TMPDIR="/var/tmp",
            ),
            check=False,
        )
        if native.is_dpkg_journal_dirty():
            raise ValueError("The package journal did not recover")


@contextmanager
def retained_cache(state, record, *, recover=False):
    native = packages.native_tools()
    packages.set_policy(native.apt_pkg.config)
    data = state / (record["id"] + ".data")
    lists, archives = data / "lists", data / "archives"
    if lists.is_symlink() or archives.is_symlink() or not archives.is_dir():
        raise ValueError("Retained package inputs are unavailable")
    if (
        snapshot_digest(lists) != record["indexes"]
        or repository_digest() != record["sources"]
    ):
        raise ValueError("Retained package indexes or repository configuration changed")
    config = native.apt_pkg.config
    config.set("Dir::State::lists", str(lists) + "/")
    config.set("Dir::Cache::archives", str(archives) + "/")
    if native.is_dpkg_journal_dirty():
        if not recover:
            raise ValueError("The package database journal needs reviewed recovery")
        recover_journal(
            native,
            record,
            data,
            lambda: save(state / (record["id"] + ".json"), record, "installing"),
        )
    # Reacquire the native lock and revalidate the package state below. If a
    # different package manager ran between locks, its changes cannot silently
    # expand this reviewed plan; another dirty journal also fails this lock.
    with native.apt_pkg.SystemLock():
        cache = native.UnattendedUpgradesCache(rootdir=None)
        try:
            yield native, cache, archives
        finally:
            cache.close()


def mark_retained(native, cache, record):
    selected = {row["name"] for row in record["packages"]}
    if other_packages(cache, selected) != record["other_packages"] or any(
        package.name not in selected
        and package._pkg.current_state not in {0, 5, 6, 7, 8}
        for package in cache
    ):
        raise ValueError("Packages outside the reviewed maintenance changed")
    cache.clear()
    for row in record["packages"]:
        package = cache[row["name"]]
        if package._pkg.selected_state == native.apt_pkg.SELSTATE_HOLD:
            raise ValueError("A reviewed package is now on hold")
        installed = package.installed.version if package.installed else None
        if installed not in {row["installed"], row["candidate"]}:
            raise ValueError("A reviewed package changed version unexpectedly")
        versions = [
            value
            for value in package.versions
            if value.version == row["candidate"]
            and value.record.get("SHA256") == row["sha256"]
        ]
        if len(versions) != 1:
            raise ValueError("The retained package version is unavailable")
        package.candidate = versions[0]
        # A partially configured exact version also needs the native package
        # manager to complete configuration; no new version is selected.
        package.mark_install(
            auto_fix=False, auto_inst=False, from_user=not package.is_auto_installed
        )
    changes = cache.get_changes()
    if cache.broken_count or any(
        package.name not in selected
        or package.marked_delete
        or package.marked_downgrade
        or (
            package.marked_reinstall
            and package._pkg.inst_state != native.apt_pkg.INSTSTATE_REINSTREQ
        )
        for package in changes
    ):
        raise ValueError("Recovery would change packages outside the reviewed plan")


def package_state_passed(native, cache, record):
    cache.open()
    if cache.broken_count or native.is_dpkg_journal_dirty():
        return False
    if any(
        package._pkg.current_state not in {0, 5, 6} or package._pkg.inst_state != 0
        for package in cache
    ):
        return False
    return (
        all(
            row["name"] in cache
            and cache[row["name"]].installed is not None
            and cache[row["name"]].installed.version == row["candidate"]
            and cache[row["name"]]._pkg.current_state
            == native.apt_pkg.CURSTATE_INSTALLED
            for row in record["packages"]
        )
        and other_packages(cache, {row["name"] for row in record["packages"]})
        == record["other_packages"]
    )


def install_progress(native):
    class Progress(native.apt.progress.base.InstallProgress):
        def fork(self):
            pid = os.fork()
            if pid == 0:
                with open(os.devnull, "r+b") as handle:
                    for descriptor in (0, 1, 2):
                        os.dup2(handle.fileno(), descriptor)
            return pid

    return Progress()


def install(state, identity, expected, *, recover=False):
    if (state / f"{identity}.closed").exists() or (
        state / f"{identity}.closed"
    ).is_symlink():
        raise ValueError("Completed host maintenance cannot start package work again")
    path = state / f"{identity}.json"
    record = read_record(path)
    if record["id"] != identity or record["fingerprint"] != expected:
        raise ValueError("Package maintenance identity belongs to another plan")
    with retained_cache(state, record, recover=recover) as (native, cache, archives):
        if package_state_passed(native, cache, record):
            save(path, record, "installed")
            return public_record(record)
        if record["stage"] != "prepared" and not recover:
            raise ValueError(
                "Interrupted package installation needs a fresh recovery review"
            )
        if not recover and hash_status() != record["baseline"]:
            raise ValueError("The package database changed after preparation")
        mark_retained(native, cache, record)
        # Recheck retained downloads, including local configuration-file changes,
        # before the durable marker admitting dpkg. Missing downloads may be
        # fetched only from the retained signed index at the exact reviewed hash.
        outstanding = [
            row
            for row in record["packages"]
            if cache[row["name"]].marked_install or cache[row["name"]].marked_upgrade
        ]
        if outstanding:
            verify_downloads(native, cache, outstanding, archives)
        storage.unpack_capacity(archives, record["packages"])
        os.environ["DEBIAN_FRONTEND"] = "noninteractive"
        os.environ["APT_LISTCHANGES_FRONTEND"] = "none"
        os.environ["TMPDIR"] = "/var/tmp"
        config = native.apt_pkg.config
        config.clear("DPkg::Options")
        config.set("DPkg::Options::vidi-default", "--force-confdef")
        config.set("DPkg::Options::vidi-preserve", "--force-confold")
        config.set("Commandline::AsString", "Vidi reviewed Ubuntu security maintenance")
        save(path, record, "installing")
        try:
            if not cache.commit(
                install_progress=install_progress(native), allow_unauthenticated=False
            ):
                raise ValueError("The native package manager did not complete")
            if not package_state_passed(native, cache, record):
                raise ValueError("Installed package state did not pass verification")
            save(path, record, "installed")
            return public_record(record)
        except Exception:
            save(path, record, "recovery_required")
            raise


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "action", choices=["prepare", "install", "recover", "status", "finalize"]
    )
    parser.add_argument("--state", type=Path, default=DEFAULT_STATE)
    parser.add_argument("--id", required=True)
    parser.add_argument("--fingerprint", required=True)
    args = parser.parse_args()
    try:
        if not IDENTITY.fullmatch(args.id) or not SHA256.fullmatch(args.fingerprint):
            raise ValueError("Invalid package maintenance identity")
        state = args.state / "security-updates"
        if state.is_symlink():
            raise ValueError("Invalid package maintenance state")
        state.mkdir(mode=0o700, exist_ok=True)
        with redirect_stdout(sys.stderr):
            if args.action == "prepare":
                result = prepare(state, args.id, args.fingerprint)
            elif args.action == "finalize":
                result = retention.close(state, args.id, args.fingerprint, read_record)
            elif args.action == "status":
                record = read_record(state / f"{args.id}.json")
                if record["id"] != args.id or record["fingerprint"] != args.fingerprint:
                    raise ValueError("Package maintenance identity changed")
                result = public_record(record)
            else:
                result = install(
                    state, args.id, args.fingerprint, recover=args.action == "recover"
                )
        print(packages.encoded(result))
        return 0
    except Exception:  # noqa: BLE001 - do not publish native repository or maintainer-script errors.
        print(
            packages.encoded(
                {
                    "format": 1,
                    "available": False,
                    "reason": "Ubuntu package maintenance requires review",
                }
            )
        )
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
