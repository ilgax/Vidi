#!/usr/bin/env python3
"""Fail closed unless all host runners have the pre-job interlock installed."""

import os
import sys
import tempfile
from pathlib import Path

HOOK = "/usr/local/lib/vidi/runner-job-start.sh"
HOOK_KEY = "ACTIONS_RUNNER_HOOK_JOB_STARTED"
COMPLETED_HOOK = "/usr/local/lib/vidi/runner-job-completed.sh"
COMPLETED_KEY = "ACTIONS_RUNNER_HOOK_JOB_COMPLETED"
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


def hook_values(path, key=HOOK_KEY):
    return [
        line.split("=", 1)[1]
        for line in path.read_text().splitlines()
        if line.startswith(key + "=")
    ]


def check_idle(registry=REGISTRY, proc=Path("/proc")):
    roots = {Path(line) for line in registry.read_text().splitlines() if line}
    if not roots or any(hook_values(root / ".env") != [HOOK] or
                        hook_values(root / ".env", COMPLETED_KEY) != [COMPLETED_HOOK] for root in roots):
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
            for key, hook in ((HOOK_KEY, HOOK), (COMPLETED_KEY, COMPLETED_HOOK)):
                matches = [value for value in values if value.startswith((key + "=").encode())]
                if matches and matches != [(key + "=" + hook).encode()]:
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
        if env.exists() and hook_values(env, COMPLETED_KEY) not in ([], [COMPLETED_HOOK]):
            raise ValueError("Existing completed-job hook found; integrate it explicitly before installing")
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
            protected = path.name in {"runner-maintenance.env", "runner-maintenance.policy", "runner-maintenance.runners"}
            mode = default_mode if protected or not path.exists() else info.st_mode & 0o777
            owner, group = (0, 0) if protected and os.geteuid() == 0 else (info.st_uid, info.st_gid)
            metadata = (mode, owner, group)
            if path.exists():
                original_metadata = (info.st_mode & 0o777, info.st_uid, info.st_gid)
                backups[path] = stage_file(path, path.read_bytes(), original_metadata)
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


def install_hooks(roots, registry=REGISTRY, config=None, mode=None, policy=None):
    roots = validate_install(roots, registry)
    changes = []
    for root in sorted(roots):
        env = root / ".env"
        original = env.read_bytes() if env.exists() else b""
        content = original
        if not env.exists() or not hook_values(env):
            content += f"\n{HOOK_KEY}={HOOK}\n".encode()
        if not env.exists() or not hook_values(env, COMPLETED_KEY):
            content += f"{COMPLETED_KEY}={COMPLETED_HOOK}\n".encode()
        if content != original:
            changes.append((env, content, 0o600))
    if config is not None:
        if policy.is_symlink():
            raise ValueError("Runner maintenance policy must not be a symlink")
        config_content, policy_content = prepare_config(config, mode)
        changes.append((config, config_content, 0o600))
        changes.append((policy, policy_content, 0o644))
    changes.append((registry, registry_bytes(roots), 0o644))
    commit_files(changes)


def prepare_config(path, selected_mode):
    if path.is_symlink():
        raise ValueError("Runner maintenance config must not be a symlink")
    original = path.read_text() if path.exists() else ""
    lines = original.splitlines(keepends=True)
    values = {}
    for line in lines:
        if "=" in line and not line.lstrip().startswith("#"):
            key, value = line.strip().split("=", 1)
            if key.startswith("VIDI_RUNNER_"):
                if key in values:
                    raise ValueError("Duplicate runner maintenance config")
                values[key] = value.strip().strip('"\'')
    old_values = values.copy()
    old_mode = values.get("VIDI_RUNNER_HOST_MODE")
    if old_mode not in (None, "dedicated", "shared"):
        raise ValueError("Invalid existing host mode")
    if selected_mode not in (None, "dedicated", "shared"):
        raise ValueError("Invalid selected host mode")
    mode = selected_mode or old_mode
    if mode is None:
        raise ValueError("--host-mode is required on first V2 installation")
    defaults = {"dedicated": (12, 8, 5, 4), "shared": (15, 10, 7, 5)}[mode]
    target = {
        "VIDI_RUNNER_HOST_MODE": mode,
        "VIDI_RUNNER_NAME": "", "VIDI_RUNNER_WORK_DIR": "", "VIDI_RUNNER_DISK_PATH": "/",
        "VIDI_RUNNER_CLEANUP_THRESHOLD": "70", "VIDI_RUNNER_WARNING_THRESHOLD": "80",
        "VIDI_RUNNER_CRITICAL_THRESHOLD": "90", "VIDI_RUNNER_RESOLVE_THRESHOLD": "70",
        "VIDI_RUNNER_CLEANUP_FREE_GIB": str(defaults[0]), "VIDI_RUNNER_WARNING_FREE_GIB": str(defaults[1]),
        "VIDI_RUNNER_CRITICAL_FREE_GIB": str(defaults[2]), "VIDI_RUNNER_ADMISSION_FREE_GIB": str(defaults[3]),
        "VIDI_RUNNER_CONCURRENT_ADMISSION_FREE_GIB": "10", "VIDI_RUNNER_CACHE_MAX_AGE": "72h",
        "VIDI_RUNNER_DIAG_MAX_AGE": "336h", "VIDI_RUNNER_TEMP_MAX_AGE": "24h",
        "VIDI_RUNNER_HEALTH_URL": "", "VIDI_RUNNER_HEALTH_KEY": "",
    }
    legacy = {"VIDI_RUNNER_CLEANUP_THRESHOLD": "75", "VIDI_RUNNER_WARNING_THRESHOLD": "80",
              "VIDI_RUNNER_CRITICAL_THRESHOLD": "90", "VIDI_RUNNER_RESOLVE_THRESHOLD": "75",
              "VIDI_RUNNER_CACHE_MAX_AGE": "168h"}
    for key, default in target.items():
        if key not in values or key == "VIDI_RUNNER_HOST_MODE":
            values[key] = default
        elif old_mode is None and key in legacy and values[key] == legacy[key]:
            values[key] = default
        elif old_mode != mode and key.endswith("_FREE_GIB"):
            previous = {"dedicated": (12, 8, 5, 4), "shared": (15, 10, 7, 5)}[old_mode]
            free_keys = ["VIDI_RUNNER_CLEANUP_FREE_GIB", "VIDI_RUNNER_WARNING_FREE_GIB",
                         "VIDI_RUNNER_CRITICAL_FREE_GIB", "VIDI_RUNNER_ADMISSION_FREE_GIB"]
            if key in free_keys and values[key] == str(previous[free_keys.index(key)]):
                values[key] = default
    seen = set()
    updated = []
    for line in lines:
        key = line.split("=", 1)[0].strip()
        if key in target:
            updated.append(line if key in old_values and values[key] == old_values[key]
                           else f"{key}={values[key]}\n")
            seen.add(key)
        else:
            updated.append(line)
    updated.extend(f"{key}={values[key]}\n" for key in target if key not in seen)
    public_keys = [key for key in target if key not in
                   ("VIDI_RUNNER_NAME", "VIDI_RUNNER_WORK_DIR", "VIDI_RUNNER_HEALTH_URL", "VIDI_RUNNER_HEALTH_KEY")]
    public = "".join(f"{key}={values[key]}\n" for key in public_keys)
    return "".join(updated).encode(), public.encode()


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
        exact = {f"{HOOK_KEY}={HOOK}".encode(), f"{COMPLETED_KEY}={COMPLETED_HOOK}".encode()}
        content = b"".join(
            line
            for line in original.splitlines(keepends=True)
            if line.rstrip(b"\r\n") not in exact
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
            registry = Path(args[1])
            if len(args) >= 6 and args[2] == "--config":
                config, policy, mode, roots = Path(args[3]), Path(args[4]), args[5], args[6:]
                if policy.is_symlink():
                    raise ValueError("Runner maintenance policy must not be a symlink")
                prepared = prepare_config(config, None if mode == "-" else mode)
                if validate:
                    validate_install(roots, registry)
                else:
                    install_hooks(roots, registry, config, None if mode == "-" else mode, policy)
            else:
                (validate_install if validate else install_hooks)(args[2:], registry)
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
