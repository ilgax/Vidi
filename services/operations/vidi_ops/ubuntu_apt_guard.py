"""Serialize Ubuntu's stock automatic-update services with Vidi maintenance.

Run using Ubuntu's system Python. Native timers retain index/cache maintenance;
package installation and reboot use Vidi's approved maintenance workflow.
"""

import argparse
import json
import os
import platform
import stat
import subprocess
import sys
from pathlib import Path

CONFIG = Path("/etc/vidi/operations-executor.json")
HELPER = "/opt/vidi-operations/current/services/operations/vidi_ops/ubuntu_apt_guard.py"
NATIVE = "/usr/lib/apt/apt.systemd.daily"
UNITS = {"apt-daily.service": "update", "apt-daily-upgrade.service": "install"}
SYSTEMD = Path("/etc/systemd/system")
DROP_IN = "90-vidi-maintenance.conf"
APT_POLICY = Path("/etc/apt/apt.conf.d/99vidi-operations-maintenance")
POLICY_CONTENT = (
    "// Vidi coordinates reboot and installation through reviewed maintenance.\n"
    'Unattended-Upgrade::Automatic-Reboot "false";\n'
    'Unattended-Upgrade::InstallOnShutdown "false";\n'
    'APT::Periodic::Unattended-Upgrade "0";\n'
)


def policy_ready():
    if os.environ.get("APT_CONFIG"):
        return False
    import apt_pkg

    apt_pkg.init_config()
    return apt_pkg.config.find(
        "APT::Periodic::Unattended-Upgrade", ""
    ) == "0" and not any(
        apt_pkg.config.find_b("Unattended-Upgrade::" + name, False)
        for name in ("Automatic-Reboot", "InstallOnShutdown")
    )


def configuration(path=CONFIG, *, allow_verifier=False):
    info = path.lstat()
    if (
        not stat.S_ISREG(info.st_mode)
        or info.st_uid != 0
        or info.st_mode & 0o077
        or info.st_size > 16384
    ):
        raise ValueError("The executor identity must be a protected root-owned file")
    value = json.loads(path.read_bytes())
    if isinstance(value, dict) and value.get("role") == "verifier" and allow_verifier:
        return None
    if not isinstance(value, dict) or value.get("role") != "production":
        raise ValueError("APT coordination requires a production executor")
    root = Path(value["root"])
    if not root.is_absolute() or not root.is_dir():
        raise ValueError("The production runtime directory is unavailable")
    return root.resolve()


def supported():
    info = platform.freedesktop_os_release()
    return info.get("ID") == "ubuntu" and info.get("VERSION_ID") == "24.04"


def drop_in(action):
    if action not in UNITS.values():
        raise ValueError("Unsupported native update action")
    return (
        "# Managed by the versioned Vidi Operations installer.\n"
        "[Service]\nExecStart=\n"
        f"ExecStart=/usr/bin/python3 {HELPER} {action}\n"
    )


def show_command():
    return [
        "systemctl",
        "show",
        "--no-pager",
        "--property=Id,LoadState,ActiveState,NeedDaemonReload,ExecStart",
        *UNITS,
    ]


def coordination(code, output):
    """Read positive systemd evidence without exposing arbitrary command lines."""
    if code or len(output) > 16384:
        return "unavailable"
    seen = {}
    for section in output.strip().split("\n\n"):
        values = {}
        for line in section.splitlines():
            key, separator, value = line.partition("=")
            if not separator or key in values:
                return "unavailable"
            values[key] = value
        unit = values.get("Id")
        if (
            unit not in UNITS
            or unit in seen
            or set(values)
            != {"Id", "LoadState", "ActiveState", "NeedDaemonReload", "ExecStart"}
        ):
            return "unavailable"
        action = UNITS[unit]
        # A oneshot unit can contain multiple ExecStart commands. Require one
        # exact guarded invocation and reject appended or overridden commands.
        command = values["ExecStart"]
        expected = (
            f"path=/usr/bin/python3 ; argv[]=/usr/bin/python3 {HELPER} {action} ;"
        )
        if (
            values["LoadState"] != "loaded"
            or values["NeedDaemonReload"] != "no"
            or not command.startswith("{ " + expected)
            or command.count("argv[]=") != 1
            or command.count("path=") != 1
            or not command.endswith(" }")
        ):
            return "unavailable"
        seen[unit] = values["ActiveState"]
    if set(seen) != set(UNITS):
        return "unavailable"
    return (
        "ready"
        if all(value in {"inactive", "failed"} for value in seen.values())
        else "busy"
    )


def run_native(root, action):
    import fcntl

    if action not in UNITS.values():
        raise ValueError("Unsupported native update action")
    directory = root / ".deploy"
    if directory.is_symlink() or not directory.is_dir():
        raise ValueError("Production maintenance admission is unavailable")
    descriptor = os.open(
        directory / "operations.lock",
        os.O_WRONLY | os.O_CREAT | os.O_NOFOLLOW | os.O_NONBLOCK,
        0o600,
    )
    try:
        if not stat.S_ISREG(os.fstat(descriptor).st_mode):
            raise ValueError("Invalid production operation lock")
        try:
            fcntl.flock(descriptor, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except BlockingIOError:
            print(
                "Ubuntu automatic update deferred: a production operation is running."
            )
            return 0
        owner = directory / "maintenance-owner"
        if owner.exists() or owner.is_symlink():
            # No native timer may inherit a maintenance identity, even if its
            # environment contains an old executor descriptor or matching ID.
            print(
                "Ubuntu automatic update deferred: host maintenance requires recovery."
            )
            return 0
        environment = dict(os.environ)
        environment.pop("VIDI_MAINTENANCE_ID", None)
        environment.pop("VIDI_OPERATIONS_LOCK_FD", None)
        if not policy_ready():
            raise ValueError(
                "Native package installation must remain under Vidi maintenance control"
            )
        # Preserve existing APT policy and logging, and hold the lock until every
        # native child using its inherited descriptor has finished.
        return subprocess.run(
            [NATIVE, action],
            stdin=subprocess.DEVNULL,
            env=environment,
            pass_fds=(descriptor,),
            check=False,
        ).returncode
    finally:
        os.close(descriptor)


def retained_file(path):
    try:
        info = path.lstat()
    except FileNotFoundError:
        return None
    if not stat.S_ISREG(info.st_mode) or info.st_size > 16384:
        raise ValueError("Invalid previous Ubuntu coordination file")
    return path.read_bytes(), stat.S_IMODE(info.st_mode), info.st_uid, info.st_gid


def install():
    """Install only our drop-ins; never stop an active native package operation."""
    configuration()
    if not supported() or not Path(NATIVE).is_file():
        raise ValueError("Ubuntu 24.04 automatic-update services are required")
    previous, changed = {}, []
    try:
        # Retain package selection and timer cadence, but route installation
        # and reboots through Vidi's backup/drain/recovery workflow. Ubuntu's
        # running shutdown helper rereads APT config before deciding to install.
        if APT_POLICY.parent.is_symlink() or APT_POLICY.is_symlink():
            raise ValueError("Invalid Ubuntu maintenance policy path")
        previous[APT_POLICY] = retained_file(APT_POLICY)
        changed.append(APT_POLICY)
        write(APT_POLICY, POLICY_CONTENT.encode())
        for unit, action in UNITS.items():
            path = SYSTEMD / (unit + ".d") / DROP_IN
            if path.parent.is_symlink() or path.is_symlink():
                raise ValueError("Invalid update coordination drop-in")
            path.parent.mkdir(mode=0o755, exist_ok=True)
            previous[path] = retained_file(path)
            changed.append(path)
            write(path, drop_in(action).encode())
        subprocess.run(["systemctl", "daemon-reload"], check=True)
        result = subprocess.run(
            show_command(), capture_output=True, text=True, check=False
        )
        if (
            coordination(result.returncode, result.stdout) == "unavailable"
            or not policy_ready()
        ):
            raise ValueError(
                "Native update services do not use the guarded entry points"
            )
    except Exception:
        for path in reversed(changed):
            if previous[path] is None:
                path.unlink(missing_ok=True)
            else:
                content, mode, uid, gid = previous[path]
                write(path, content, mode=mode, owner=(uid, gid))
        subprocess.run(["systemctl", "daemon-reload"], check=False)
        raise


def write(path, content, *, mode=0o644, owner=None):
    import tempfile

    descriptor, temporary = tempfile.mkstemp(prefix=".vidi-", dir=path.parent)
    try:
        with os.fdopen(descriptor, "wb") as handle:
            if owner is not None:
                os.fchown(handle.fileno(), *owner)
            os.fchmod(handle.fileno(), mode)
            handle.write(content)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temporary, path)
        directory = os.open(path.parent, os.O_RDONLY)
        try:
            os.fsync(directory)
        finally:
            os.close(directory)
    finally:
        if os.path.exists(temporary):
            os.unlink(temporary)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("action", choices=["update", "install", "configure", "policy"])
    args = parser.parse_args()
    try:
        if os.geteuid() != 0:
            raise ValueError("Root execution is required")
        if args.action == "configure":
            if supported() and configuration(allow_verifier=True) is not None:
                install()
            return 0
        if not supported():
            raise ValueError("Ubuntu 24.04 execution is required")
        if not policy_ready():
            raise ValueError(
                "Ubuntu automatic installation or reboot is unmanaged"
            )
        if args.action == "policy":
            print('{"safe":true}')
            return 0
        return run_native(configuration(), args.action)
    except Exception:  # noqa: BLE001 - identity files and native argv stay private.
        print(
            "Ubuntu update coordination is unavailable; inspect Operations prerequisites.",
            file=sys.stderr,
        )
        return 1


if __name__ == "__main__":
    raise SystemExit(main())
