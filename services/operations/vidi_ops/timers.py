"""Restore only shipped backup schedules; never accept unit text or commands."""

import hashlib
import os
import re
import stat
import tempfile
from pathlib import Path

from .contracts import TIMERS, digest

SYSTEMD = Path("/etc/systemd/system")
TEMPLATES = Path(__file__).resolve().parents[3] / "deploy/systemd"
PROPERTIES = (
    "Id",
    "LoadState",
    "ActiveState",
    "UnitFileState",
    "FragmentPath",
    "DropInPaths",
    "NeedDaemonReload",
)


def permitted(role):
    return {"production": TIMERS[:3], "verifier": TIMERS[3:]}[role]


def file_state(path):
    """Fixed paths only. Do not follow masks or include file contents in results."""
    try:
        info = path.lstat()
    except FileNotFoundError:
        return {"kind": "missing"}
    if stat.S_ISLNK(info.st_mode):
        return {"kind": "mask" if os.readlink(path) == "/dev/null" else "symlink"}
    if not stat.S_ISREG(info.st_mode) or info.st_size > 16384:
        return {"kind": "invalid"}
    # The containing systemd directory is root-controlled. O_NOFOLLOW also
    # prevents replacing a fixed file with a link between lstat and open.
    fd = os.open(path, os.O_RDONLY | getattr(os, "O_NOFOLLOW", 0))
    with os.fdopen(fd, "rb") as source:
        content = source.read(16385)
        actual = os.fstat(source.fileno())
    if len(content) > 16384 or not stat.S_ISREG(actual.st_mode):
        return {"kind": "invalid"}
    return {
        "kind": "file",
        "sha256": hashlib.sha256(content).hexdigest(),
        "mode": stat.S_IMODE(actual.st_mode),
        "uid": actual.st_uid,
    }


def write_unit(path, content):
    fd, temporary = tempfile.mkstemp(prefix=".vidi-timer-", dir=path.parent)
    try:
        with os.fdopen(fd, "wb") as target:
            os.fchmod(target.fileno(), 0o644)
            os.fchown(target.fileno(), 0, 0)
            target.write(content)
            target.flush()
            os.fsync(target.fileno())
        # This also atomically replaces a reviewed /dev/null mask, never its target.
        os.replace(temporary, path)
        fd = os.open(path.parent, os.O_DIRECTORY)
        try:
            os.fsync(fd)
        finally:
            os.close(fd)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


class BackupTimers:
    def __init__(self, adapter):
        self.adapter = adapter

    def desired(self, timer):
        if timer not in permitted(self.adapter.role):
            raise ValueError("Timer is not available on this host")
        root = str(self.adapter.root)
        if not re.fullmatch(r"/[A-Za-z0-9_/-]{1,200}", root):
            raise ValueError("Runtime path is not supported by the shipped schedules")
        result = {}
        for name in (timer, timer.replace(".timer", ".service")):
            source = TEMPLATES / name
            info = file_state(source)
            if info["kind"] != "file" or info["mode"] & 0o022 or info["uid"] != 0:
                raise ValueError("Shipped backup timer definitions are unavailable")
            content = source.read_text().replace("\r\n", "\n")
            content = content.replace("/opt/vidi", root)
            if name.endswith(".service"):
                content = content.replace(
                    "[Service]\n", f"[Service]\nEnvironment=VIDI_ROOT={root}\n", 1
                )
            result[name] = content.encode()
        return result

    def show(self, unit):
        properties = PROPERTIES + (
            ("Result", "ExecMainStatus")
            if unit.endswith(".service")
            else ("NextElapseUSecRealtime",)
        )
        code, output = self.adapter.runner.run(
            [
                "systemctl",
                "show",
                "--no-pager",
                "--property=" + ",".join(properties),
                unit,
            ],
            timeout=5,
            stdout_only=True,
        )
        values = {}
        for line in output.splitlines():
            key, sep, value = line.partition("=")
            if not sep or key not in properties or key in values or len(value) > 2048:
                raise ValueError("Backup timer state is unavailable")
            values[key] = value
        # systemctl show can return nonzero for a unit which is absent; require
        # its explicit not-found record instead of treating any failure as absent.
        if (
            set(values) != set(properties)
            or values["Id"] != unit
            or (code and values["LoadState"] != "not-found")
        ):
            raise ValueError("Backup timer state is unavailable")
        if values["ActiveState"] not in {
            "active",
            "reloading",
            "inactive",
            "failed",
            "activating",
            "deactivating",
            "maintenance",
            "refreshing",
        }:
            raise ValueError("Backup timer state is unavailable")
        if unit.endswith(".service") and (
            values["Result"]
            not in {
                "success",
                "resources",
                "timeout",
                "exit-code",
                "signal",
                "core-dump",
                "watchdog",
                "start-limit-hit",
                "exec-condition",
                "oom-kill",
                "protocol",
            }
            or not re.fullmatch(r"[0-9]{1,3}", values["ExecMainStatus"])
        ):
            raise ValueError("Backup job state is unavailable")
        return values

    def snapshot(self, timer):
        desired = self.desired(timer)
        files = {name: file_state(SYSTEMD / name) for name in desired}
        units = {name: self.show(name) for name in desired}
        revision = digest(
            {
                "desired": {
                    name: hashlib.sha256(value).hexdigest()
                    for name, value in desired.items()
                },
                "files": files,
                "loaded": {
                    name: {
                        key: value[key]
                        for key in (
                            "LoadState",
                            "UnitFileState",
                            "FragmentPath",
                            "DropInPaths",
                            "NeedDaemonReload",
                        )
                    }
                    for name, value in units.items()
                },
            }
        )
        return desired, files, units, revision

    def issue(self, timer, desired, files, units):
        for name, value in units.items():
            if value["DropInPaths"]:
                return "overrides"
            if files[name]["kind"] in {"symlink", "invalid"}:
                return "unsupported_file"
            fragment = value["FragmentPath"]
            if fragment and fragment not in {str(SYSTEMD / name), "/dev/null"}:
                return "unmanaged_definition"
        service = units[timer.replace(".timer", ".service")]
        if service["ActiveState"] not in {"inactive", "failed"}:
            return "service_busy"
        return None

    def inspect(self, timer):
        result = {"name": timer, "available": False, "repairable": False}
        try:
            desired, files, units, revision = self.snapshot(timer)
            issue = self.issue(timer, desired, files, units)
            current = units[timer]
            service = units[timer.replace(".timer", ".service")]
            definitions_match = all(
                files[name]
                == {
                    "kind": "file",
                    "sha256": hashlib.sha256(content).hexdigest(),
                    "mode": 0o644,
                    "uid": 0,
                }
                and units[name]["LoadState"] == "loaded"
                and units[name]["NeedDaemonReload"] == "no"
                and not units[name]["DropInPaths"]
                and units[name]["FragmentPath"] == str(SYSTEMD / name)
                for name, content in desired.items()
            )
            # Keep the previous textual contract for older dashboards/monitors.
            result.update(
                available=True,
                revision=revision,
                repairable=issue is None,
                repair_issue=issue,
                definitions_match=definitions_match,
                active=current["ActiveState"],
                enabled=current["UnitFileState"],
                service_state=service["ActiveState"],
                service_result=service["Result"],
                service_exit=service["ExecMainStatus"],
                status="\n".join(
                    f"{key}={current[key]}"
                    for key in (
                        "ActiveState",
                        "UnitFileState",
                        "NextElapseUSecRealtime",
                    )
                ),
            )
            result["ready"] = (
                definitions_match
                and current["ActiveState"] == "active"
                and current["UnitFileState"] == "enabled"
            )
        except (OSError, ValueError):
            result["repair_issue"] = "unavailable"
        return result

    def repair(self, timer, revision, run):
        """Called under the host lock. Repeating repair converges to shipped files.

        A crash or failed reload leaves the operation unresolved/failed. A fresh
        inspection shows any drift, and a new reviewed repair completes it without
        stopping a service or restoring an arbitrary previous command definition.
        """
        desired, files, units, current = self.snapshot(timer)
        if current != revision:
            raise ValueError(
                "Timer configuration changed; refresh diagnostics and review again"
            )
        issue = self.issue(timer, desired, files, units)
        if issue:
            raise ValueError("Backup timer repair is unavailable: " + issue)
        info = SYSTEMD.lstat()
        if not stat.S_ISDIR(info.st_mode) or info.st_uid != 0 or info.st_mode & 0o022:
            raise ValueError("Systemd configuration directory must be root-controlled")
        required = (
            (
                "deploy/run-backup.sh",
                "deploy/operations-lock.sh",
                "docker-compose.yml",
                ".env",
            )
            if self.adapter.role == "production"
            else ("deploy/verify-backup.sh", "deploy/backup-verifier.compose.yml")
        ) + (".deploy/image-tag.env",)
        if any(
            not (self.adapter.root / name).is_file()
            or not (self.adapter.root / name).stat().st_size
            for name in required
        ):
            raise ValueError(
                "Install the backup runtime and configuration before repairing its schedule"
            )
        if self.adapter.role == "production" and not self.adapter.release():
            raise ValueError(
                "An active release is required before enabling backup schedules"
            )
        with tempfile.TemporaryDirectory(
            prefix="timer-review-", dir=self.adapter.state
        ) as staging:
            paths = []
            for name, content in desired.items():
                path = Path(staging) / name
                path.write_bytes(content)
                paths.append(str(path))
            code, _ = run(["systemd-analyze", "verify", *paths])
            if code:
                return {
                    "exit_code": code,
                    "output": "Shipped timer definitions failed validation; no installed unit was changed",
                }
        # Do not delete failed service evidence or interrupt a running backup.
        # Enabling a Persistent timer may catch up a missed run immediately.
        for name, content in desired.items():
            write_unit(SYSTEMD / name, content)
        code, _ = run(["systemctl", "daemon-reload"])
        if code:
            return {
                "exit_code": code,
                "output": "Timer definitions were restored but reload failed; refresh diagnostics before another repair",
            }
        # A pending reload or an override must never be activated as a repair.
        refreshed = self.inspect(timer)
        if not refreshed.get("definitions_match") or not refreshed["repairable"]:
            raise ValueError(
                "Loaded timer definitions could not be verified; refresh diagnostics"
            )
        code, _ = run(["systemctl", "enable", "--now", timer])
        after = self.inspect(timer)
        success = code == 0 and after.get("ready") is True
        return {
            "exit_code": 0 if success else code or 1,
            "data": {"timer": after},
            "output": "Backup schedule is enabled and active; inspect backup or verifier receipts for job success"
            if success
            else "Backup schedule activation was not confirmed; refresh diagnostics before another repair",
        }
