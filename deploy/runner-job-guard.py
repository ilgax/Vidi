#!/usr/bin/env python3
"""Fail closed unless all host runners have the pre-job interlock installed."""

import os
import sys
import tempfile
from pathlib import Path

HOOK = "/usr/local/lib/vidi/runner-job-start.sh"
HOOK_KEY = "ACTIONS_RUNNER_HOOK_JOB_STARTED"
REGISTRY = Path("/etc/vidi/runner-maintenance.runners")


def runner_processes(proc=Path("/proc")):
    for entry in proc.iterdir():
        if not entry.name.isdecimal():
            continue
        try:
            name = (entry / "comm").read_text().strip()
            if name in ("Runner.Worker", "Runner.Listener"):
                yield name, entry
        except FileNotFoundError:
            continue  # Exited while enumerating.


def hook_values(path):
    return [
        line.split("=", 1)[1]
        for line in path.read_text().splitlines()
        if line.startswith(HOOK_KEY + "=")
    ]


def check_idle(registry=REGISTRY, proc=Path("/proc")):
    roots = {Path(line) for line in registry.read_text().splitlines() if line}
    if not roots or any(hook_values(root / ".env") != [HOOK] for root in roots):
        return 2
    for name, entry in runner_processes(proc):
        if name == "Runner.Worker":
            return 1
        try:
            root = (entry / "exe").resolve(strict=True).parent.parent
            if root not in roots:
                return 2
            # An inherited environment variable must not override the .env hook.
            values = (entry / "environ").read_bytes().split(b"\0")
            for value in values:
                if (
                    value.startswith((HOOK_KEY + "=").encode())
                    and value != (HOOK_KEY + "=" + HOOK).encode()
                ):
                    return 2
        except FileNotFoundError:
            continue
    return 0


def require_stopped():
    # Changing a running listener's .env would not update its loaded settings.
    # Require every runner to be stopped; never stop/kill a job on behalf of an installer.
    if list(runner_processes()):
        raise ValueError(
            "Stop all runner services after their jobs finish before installing"
        )


def registered_roots(registry):
    if registry.is_symlink():
        raise ValueError("Runner registry must not be a symlink")
    return (
        {Path(line) for line in registry.read_text().splitlines() if line}
        if registry.exists()
        else set()
    )


def runner_root(value, strict=True):
    root = Path(value)
    if not root.is_absolute() or "\n" in str(root) or "\r" in str(root):
        raise ValueError(
            "Runner directory must be an absolute path without line breaks"
        )
    return root.resolve(strict=strict)


def validate_install(roots, registry):
    require_stopped()
    roots = {runner_root(root) for root in roots}
    if not roots:
        raise ValueError("At least one runner directory is required")
    roots.update(registered_roots(registry))
    for root in roots:
        if (
            not (root / ".runner").is_file()
            or not (root / "bin/Runner.Listener").is_file()
        ):
            raise ValueError(
                "Each argument must be a configured Linux Actions runner directory"
            )
        env = root / ".env"
        if env.is_symlink():
            raise ValueError("Runner .env must not be a symlink")
        if env.exists() and hook_values(env) not in ([], [HOOK]):
            raise ValueError(
                "Existing pre-job hook found; integrate the interlock explicitly before installing"
            )
    return roots


def stage_file(path, content, info):
    # Stage on the destination filesystem so replacement is atomic. Preserve
    # existing ownership/mode; new runner .env files belong to the runner owner.
    fd, name = tempfile.mkstemp(prefix=".vidi-runner-", dir=path.parent)
    staged = Path(name)
    try:
        with os.fdopen(fd, "wb") as output:
            output.write(content)
            os.fchmod(output.fileno(), info[0])
            if os.geteuid() == 0:
                os.fchown(output.fileno(), info[1], info[2])
            output.flush()
            os.fsync(output.fileno())
        return staged
    except BaseException:
        staged.unlink(missing_ok=True)
        raise


def commit_files(changes):
    # Prepare every new file and rollback copy before changing any .env. The
    # registry is committed last. A recoverable I/O failure rolls back earlier
    # replacements; retain backup files if even rollback encounters an I/O error.
    staged, backups, committed = {}, {}, []
    try:
        for path, content, default_mode in changes:
            info = path.stat() if path.exists() else path.parent.stat()
            mode = info.st_mode & 0o777 if path.exists() else default_mode
            metadata = (mode, info.st_uid, info.st_gid)
            if path.exists():
                backups[path] = stage_file(path, path.read_bytes(), metadata)
            else:
                backups[path] = None
            staged[path] = stage_file(path, content, metadata)
        for path, _, _ in changes:
            os.replace(staged[path], path)
            committed.append(path)
    except OSError:
        rollback_failed = False
        for path in reversed(committed):
            try:
                if backups[path] is None:
                    path.unlink()
                else:
                    os.replace(backups[path], path)
            except OSError:
                rollback_failed = True
        if rollback_failed:
            backups.clear()  # Keep recovery copies for the operator.
            raise OSError(
                "Hook update rollback failed; keep runners stopped and recover .vidi-runner-* backups"
            ) from None
        raise
    finally:
        for path in [*staged.values(), *backups.values()]:
            if path is not None:
                path.unlink(missing_ok=True)


def registry_bytes(roots):
    return "".join(str(root) + "\n" for root in sorted(roots)).encode()


def install_hooks(roots, registry=REGISTRY):
    roots = validate_install(roots, registry)
    changes = []
    for root in sorted(roots):
        env = root / ".env"
        if not env.exists() or not hook_values(env):
            original = env.read_bytes() if env.exists() else b""
            changes.append((env, original + f"\n{HOOK_KEY}={HOOK}\n".encode(), 0o600))
    changes.append((registry, registry_bytes(roots), 0o644))
    commit_files(changes)


def validate_remove(root, registry):
    require_stopped()
    root = runner_root(root, strict=False)
    roots = registered_roots(registry)
    if root not in roots:
        raise ValueError("Runner is not registered")
    if len(roots) <= 1:
        raise ValueError(
            "Cannot retire the last runner; disable maintenance and follow full uninstall"
        )
    env = root / ".env"
    if env.is_symlink():
        raise ValueError("Runner .env must not be a symlink")
    if env.exists():
        env.read_bytes()  # Validate readability before any membership change.
    return root, roots - {root}


def remove_runner(root, registry=REGISTRY):
    root, remaining = validate_remove(root, registry)
    env = root / ".env"
    changes = []
    if env.exists():
        original = env.read_bytes()
        exact = f"{HOOK_KEY}={HOOK}".encode()
        content = b"".join(
            line
            for line in original.splitlines(keepends=True)
            if line.rstrip(b"\r\n") != exact
        )
        if content != original:
            changes.append((env, content, 0o600))
    changes.append((registry, registry_bytes(remaining), 0o644))
    commit_files(changes)


if __name__ == "__main__":
    try:
        args = sys.argv[1:]
        validate = args and args[0] == "--validate"
        if validate:
            args = args[1:]
        if len(args) >= 3 and args[0] == "--install":
            (validate_install if validate else install_hooks)(args[2:], Path(args[1]))
        elif len(args) == 3 and args[0] == "--remove-runner":
            (validate_remove if validate else remove_runner)(args[2], Path(args[1]))
        elif args:
            raise ValueError("Invalid runner guard operation")
        else:
            sys.exit(check_idle())
    except (OSError, ValueError) as error:
        if len(sys.argv) > 1:
            print(str(error), file=sys.stderr)
        sys.exit(2)
