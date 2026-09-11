"""Ubuntu's native APT inspection helper, run with /usr/bin/python3.

This process uses Ubuntu's shipped python3-apt and unattended-upgrades. It can
refresh signed indexes but never installs packages. Keep stdout bounded; APT
diagnostics may contain authenticated repository URLs and belong only on stderr.
"""

import argparse
import hashlib
import importlib.machinery
import importlib.util
import json
import os
import platform
import re
import subprocess
import sys
import tempfile
import time
from contextlib import contextmanager, redirect_stdout
from pathlib import Path

ALLOWED_ORIGINS = (
    "Ubuntu:noble",
    "Ubuntu:noble-security",
    "UbuntuESMApps:noble-apps-security",
    "UbuntuESM:noble-infra-security",
)
PACKAGE_NAME = re.compile(r"[a-z0-9][a-z0-9+.-]*(?::[a-z0-9-]+)?\Z")
VERSION = re.compile(r"[A-Za-z0-9.+:~_-]{1,160}\Z")
MAX_PACKAGES = 300
INDEX_MAX_AGE = 6 * 60 * 60
LISTS = Path("/var/lib/apt/lists")
SOURCES = Path("/etc/apt")
DEFAULT_STATE = Path("/var/lib/vidi-operations-executor/security-index.json")


def private_digest(paths):
    """Hash bounded inputs without publishing repository names or credentials."""
    result = hashlib.sha256()
    remaining = 512 * 1024 * 1024
    if len(paths) > 512:
        raise ValueError("Package index inventory exceeds the inspection bound")
    for path in sorted(paths):
        if path.is_symlink() or not path.is_file():
            raise ValueError("Invalid package index input")
        result.update(encoded(str(path)).encode())
        size = path.stat().st_size
        remaining -= size
        if size > 128 * 1024 * 1024 or remaining < 0:
            raise ValueError("Package indexes exceed the inspection bound")
        checksum = hashlib.sha256()
        with path.open("rb") as handle:
            consumed = 0
            while chunk := handle.read(1024 * 1024):
                consumed += len(chunk)
                if consumed > size:
                    raise ValueError("Package index changed during inspection")
                checksum.update(chunk)
        if consumed != size:
            raise ValueError("Package index changed during inspection")
        result.update(checksum.digest())
    return result.hexdigest()


def source_digest():
    paths = list((SOURCES / "sources.list.d").glob("*.list")) + list(
        (SOURCES / "sources.list.d").glob("*.sources")
    )
    # Native cache creation adds derived compressor/progress settings to the
    # process configuration. Bind host files here and the effective update
    # policy separately in the package fingerprint after cache initialization.
    paths += list((SOURCES / "apt.conf.d").glob("*"))
    paths += list((SOURCES / "trusted.gpg.d").glob("*.gpg"))
    paths += list((SOURCES / "trusted.gpg.d").glob("*.asc"))
    for name in ("sources.list", "apt.conf", "trusted.gpg"):
        main = SOURCES / name
        if main.exists() or main.is_symlink():
            paths.append(main)
    for path in paths:
        if path.suffix not in {".list", ".sources"}:
            continue
        if path.is_symlink() or path.stat().st_size > 1024 * 1024:
            raise ValueError("Unsupported APT source configuration")
        # Source options can override global authentication/date checks. Treat
        # them as unsupported instead of describing forced trust as verification.
        text = "\n".join(
            line.split("#", 1)[0] for line in path.read_text().splitlines()
        )
        # deb822 continuation lines are part of the preceding option value.
        for line in re.sub(r"\n[ \t]+", " ", text).splitlines():
            if re.search(
                r"(?i)\b(?:trusted|allow-insecure|allow-weak|allow-downgrade-to-insecure)\s*[:=]\s*(?:yes|true|1)\b"
                r"|\b(?:check-valid-until|check-date)\s*[:=]\s*(?:no|false|0)\b",
                line,
            ):
                raise ValueError("Insecure APT source options are unsupported")
    return private_digest(paths)


def index_digest():
    return private_digest(
        [
            path
            for path in LISTS.iterdir()
            if path.name not in {"lock", "partial", "auxfiles"}
        ]
    )


def write_index_receipt(path, data):
    """The parent directory is the executor's protected local state directory."""
    if path.is_symlink() or (path.exists() and not path.is_file()):
        raise ValueError("Invalid package index receipt")
    descriptor, temporary = tempfile.mkstemp(prefix=".security-index-", dir=path.parent)
    try:
        with os.fdopen(descriptor, "wb") as handle:
            handle.write(encoded(data).encode())
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temporary, path)
        if os.name == "posix":
            directory = os.open(path.parent, os.O_RDONLY)
            try:
                os.fsync(directory)
            finally:
                os.close(directory)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def index_evidence(path, sources, indexes, now):
    try:
        if path.is_symlink() or not path.is_file() or path.stat().st_size > 2048:
            return {"index_freshness": "unverified", "index_refreshed_at": None}
        receipt = json.loads(path.read_bytes())
        completed = receipt.get("completed_at")
        matches = (
            receipt.get("format") == 1
            and receipt.get("status") == "succeeded"
            and receipt.get("sources") == sources
            and receipt.get("indexes") == indexes
            and type(completed) in {int, float}
            and 0 <= now - completed <= INDEX_MAX_AGE
        )
        return {
            "index_freshness": "fresh" if matches else "unverified",
            "index_refreshed_at": completed if matches else None,
        }
    except (OSError, ValueError, AttributeError):
        return {"index_freshness": "unverified", "index_refreshed_at": None}


def encoded(data):
    return json.dumps(data, sort_keys=True, separators=(",", ":"), allow_nan=False)


def report_json(report):
    # One package per bounded line fits the executor's streaming output cap.
    # Fingerprints still use canonical JSON independently of presentation.
    packages = report.get("packages")
    if packages is None:
        return encoded(report)
    header = encoded({key: value for key, value in report.items() if key != "packages"})
    result = (
        header[:-1]
        + ',"packages":[\n'
        + ",\n".join(encoded(package) for package in packages)
        + "\n]}"
    )
    if len(result.encode()) > 60000:
        raise ValueError("The package inspection exceeds the output bound")
    return result


def native_tools():
    if os.environ.get("APT_CONFIG"):
        raise ValueError("Alternate APT configuration is unsupported")
    release = platform.freedesktop_os_release()
    if release.get("ID") != "ubuntu" or release.get("VERSION_ID") != "24.04":
        raise ValueError("Unsupported operating system")
    path = Path("/usr/bin/unattended-upgrade")
    if (
        path.is_symlink()
        or not path.is_file()
        or path.stat().st_uid != 0
        or path.stat().st_mode & 0o022
    ):
        raise ValueError("The Ubuntu update helper is unavailable")
    loader = importlib.machinery.SourceFileLoader("vidi_native_unattended", str(path))
    spec = importlib.util.spec_from_loader(loader.name, loader)
    module = importlib.util.module_from_spec(spec)
    loader.exec_module(module)
    return module


def set_policy(config):
    """Override policy in this process only, preserving host holds/blacklists."""
    for key in ("Allowed-Origins", "Origins-Pattern", "Update-Days"):
        config.clear("Unattended-Upgrade::" + key)
    for index, origin in enumerate(ALLOWED_ORIGINS):
        config.set(f"Unattended-Upgrade::Allowed-Origins::vidi{index}", origin)
    for key in (
        "Automatic-Reboot",
        "AutoFixInterruptedDpkg",
        "InstallOnShutdown",
        "Allow-downgrade",
        "Remove-Unused-Dependencies",
        "Remove-New-Unused-Dependencies",
        "Remove-Unused-Kernel-Packages",
    ):
        config.set("Unattended-Upgrade::" + key, "false")
    config.set(
        "Unattended-Upgrade::Package-Blacklist::vidi-database",
        r"^postgresql(?:-[0-9]+)?$",
    )
    for key in (
        "APT::Get::AllowUnauthenticated",
        "Acquire::AllowInsecureRepositories",
        "Acquire::AllowDowngradeToInsecureRepositories",
    ):
        config.set(key, "false")
    config.set("Acquire::Check-Valid-Until", "true")
    config.set("Acquire::https::Verify-Peer", "true")
    config.set("Acquire::https::Verify-Host", "true")
    config.set("Debug::NoLocking", "false")
    config.set("Acquire::Retries", "1")
    config.set("Acquire::http::Timeout", "20")
    config.set("Acquire::https::Timeout", "20")
    for key in config.keys():  # noqa: SIM118 - apt_pkg.Configuration is not an iterable dict.
        name = key.lower()
        if name.startswith("acquire::") and (
            (
                name.endswith(
                    (
                        "::verify-peer",
                        "::verify-host",
                        "::check-valid-until",
                        "::check-date",
                    )
                )
                and not config.find_b(key)
            )
            or (
                name.endswith(
                    (
                        "::allowinsecurerepositories",
                        "::allowdowngradetoinsecurerepositories",
                        "::allowweakrepositories",
                    )
                )
                and config.find_b(key)
            )
        ):
            raise ValueError("Insecure APT transport options are unsupported")
    if (
        tuple(config.value_list("Unattended-Upgrade::Allowed-Origins"))
        != ALLOWED_ORIGINS
    ):
        raise ValueError("The native package policy could not be constrained")


def describe_package(package, native):
    candidate, installed = package.candidate, package.installed
    if (
        len(package.name) > 160
        or not PACKAGE_NAME.fullmatch(package.name)
        or candidate is None
        or not VERSION.fullmatch(candidate.version)
    ):
        raise ValueError("Invalid package metadata")
    if installed is not None and (
        not VERSION.fullmatch(installed.version)
        or native.apt_pkg.version_compare(candidate.version, installed.version) <= 0
    ):
        raise ValueError(
            "Package downgrade or reinstall is outside security maintenance"
        )
    if package.marked_delete or package.marked_downgrade or package.marked_reinstall:
        raise ValueError(
            "Package removal, downgrade or reinstall is outside security maintenance"
        )
    origins = [
        origin
        for origin in candidate.origins
        if origin.trusted and f"{origin.origin}:{origin.archive}" in ALLOWED_ORIGINS
    ]
    if not origins:
        raise ValueError("Package does not have a trusted Ubuntu security origin")
    checksum = candidate.record.get("SHA256", "")
    if not re.fullmatch(r"[a-f0-9]{64}", checksum):
        raise ValueError("Package does not have its signed-index checksum")
    return {
        "name": package.name,
        "installed": installed.version if installed else None,
        "candidate": candidate.version,
        "sha256": checksum,
        "security": any(origin.archive.endswith("-security") for origin in origins),
    }


def refresh_indexes():
    # APT otherwise accepts partial failures and can silently retain old indexes.
    # Output may include authenticated repository URLs; never publish it.
    command = ["/usr/bin/apt-get"]
    for setting in (
        "APT::Update::Error-Mode=any",
        "APT::Get::AllowUnauthenticated=false",
        "Acquire::AllowInsecureRepositories=false",
        "Acquire::AllowDowngradeToInsecureRepositories=false",
        "Acquire::Check-Valid-Until=true",
        "Acquire::https::Verify-Peer=true",
        "Acquire::https::Verify-Host=true",
        "Debug::NoLocking=false",
        "Acquire::Retries=1",
        "Acquire::http::Timeout=20",
        "Acquire::https::Timeout=20",
    ):
        command += ["-o", setting]
    command.append("update")
    completed = subprocess.run(
        command,
        stdin=subprocess.DEVNULL,
        stdout=subprocess.DEVNULL,
        stderr=subprocess.DEVNULL,
        check=False,
        timeout=600,
        env=dict(os.environ, LC_ALL="C", DEBIAN_FRONTEND="noninteractive"),
    )
    if completed.returncode:
        raise ValueError("Package indexes could not be refreshed completely")


@contextmanager
def locked_plan(state=DEFAULT_STATE, *, refresh=False):
    native = native_tools()
    set_policy(native.apt_pkg.config)
    config = native.apt_pkg.config
    if (
        config.find_dir("Dir::State::lists") != str(LISTS) + "/"
        or config.find_file("Dir::Etc::sourcelist") != str(SOURCES / "sources.list")
        or config.find_dir("Dir::Etc::sourceparts")
        != str(SOURCES / "sources.list.d") + "/"
    ):
        raise ValueError("Alternate APT index locations are unsupported")
    if refresh:
        # Invalidate before attempting a refresh, including package-lock failure.
        write_index_receipt(state, {"format": 1, "status": "unverified"})
    with native.apt_pkg.SystemLock():
        sources = source_digest()
        if refresh:
            refresh_indexes()
        lock = LISTS / "lock"
        if lock.is_symlink():
            raise ValueError("Invalid package index lock")
        with native.apt_pkg.FileLock(str(lock)):
            report, cache = inspect_locked(native, with_cache=True)
            indexes = index_digest()
            if sources != source_digest():
                raise ValueError("APT configuration changed during index refresh")
            if refresh:
                write_index_receipt(
                    state,
                    {
                        "format": 1,
                        "status": "succeeded",
                        "completed_at": time.time(),
                        "sources": sources,
                        "indexes": indexes,
                    },
                )
            report["observed_at"] = time.time()
            report.update(
                index_evidence(state, sources, indexes, report["observed_at"])
            )
            # Bind the exact index generation and private source configuration.
            report["fingerprint"] = hashlib.sha256(
                encoded([report["fingerprint"], sources, indexes]).encode()
            ).hexdigest()
            yield native, cache, report


def inspect_packages(state=DEFAULT_STATE, *, refresh=False):
    with locked_plan(state, refresh=refresh) as (_native, _cache, report):
        return report


def inspect_locked(native, *, with_cache=False):
    if native.is_dpkg_journal_dirty():
        raise ValueError("The package database requires recovery")
    # A supplied rootdir makes python3-apt reread host configuration, which
    # can override the guarded process policy and duplicate anonymous lists.
    # None uses the already initialized system configuration and package DB.
    cache = native.UnattendedUpgradesCache(rootdir=None)
    if native.apt_pkg.config.find_file("Dir::State::status") != "/var/lib/dpkg/status":
        raise ValueError("The native package database uses an unsupported location")
    if (
        tuple(native.apt_pkg.config.value_list("Unattended-Upgrade::Allowed-Origins"))
        != ALLOWED_ORIGINS
    ):
        raise ValueError("Package policy changed while opening the native cache")
    if cache.broken_count or any(
        package._pkg.current_state
        not in {
            native.apt_pkg.CURSTATE_NOT_INSTALLED,
            native.apt_pkg.CURSTATE_CONFIG_FILES,
            native.apt_pkg.CURSTATE_INSTALLED,
        }
        or package._pkg.inst_state != native.apt_pkg.INSTSTATE_OK
        for package in cache
    ):
        raise ValueError("The package database contains broken dependencies")
    if not any(
        file.origin == "Ubuntu" and file.archive == "noble-security"
        for file in cache._cache.file_list
    ):
        raise ValueError("Ubuntu security package indexes are unavailable")
    options = native.Options()
    candidates = native.calculate_upgradable_pkgs(cache, options)
    native.mark_pkgs_to_upgrade(cache, [package.name for package in candidates])
    changes = cache.get_changes()
    if len(changes) > MAX_PACKAGES:
        raise ValueError("This update exceeds the bounded maintenance procedure")
    packages = sorted(
        (describe_package(package, native) for package in changes),
        key=lambda row: row["name"],
    )
    held = sum(
        package._pkg.selected_state == native.apt_pkg.SELSTATE_HOLD
        for package in cache
        if package.is_installed
    )
    status_path = Path("/var/lib/dpkg/status")
    with status_path.open("rb") as handle:
        status = handle.read(32 * 1024 * 1024 + 1)
    if len(status) > 32 * 1024 * 1024:
        raise ValueError("The package database exceeds the inspection bound")
    # Bind private effective APT configuration by digest, never by readback.
    fingerprint = hashlib.sha256(
        encoded(
            {
                "packages": packages,
                "held": held,
                "status": hashlib.sha256(status).hexdigest(),
                "policy": hashlib.sha256(
                    native.apt_pkg.config.dump().encode()
                ).hexdigest(),
            }
        ).encode()
    ).hexdigest()
    report = {
        "format": 1,
        "available": True,
        "observed_at": time.time(),
        "distribution": "Ubuntu 24.04",
        "packages": packages,
        "count": len(packages),
        "held_count": held,
        "fingerprint": fingerprint,
        "reboot_required": Path("/var/run/reboot-required").exists(),
        "index_freshness": "unverified",
    }
    return (report, cache) if with_cache else report


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["inspect", "refresh"])
    parser.add_argument("--state", type=Path, default=DEFAULT_STATE)
    args = parser.parse_args()
    try:
        with redirect_stdout(sys.stderr):
            report = inspect_packages(args.state, refresh=args.action == "refresh")
        print(report_json(report))
        return 0
    except Exception:  # noqa: BLE001 - never publish native repository URLs or credential-bearing errors.
        print(
            encoded(
                {
                    "format": 1,
                    "available": False,
                    "observed_at": time.time(),
                    "reason": "Ubuntu security package inspection is unavailable",
                }
            )
        )
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
