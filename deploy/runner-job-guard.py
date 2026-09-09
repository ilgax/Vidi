#!/usr/bin/env python3
"""Fail closed unless all host runners have the pre-job interlock installed."""

import os
import sys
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


def install_hooks(roots, registry=REGISTRY):
    # Changing a running listener's .env would not update its loaded settings.
    # Require every runner to be stopped; never stop/kill a job on behalf of an installer.
    if list(runner_processes()):
        raise ValueError(
            "Stop all runner services after their jobs finish before installing"
        )
    roots = {Path(root).resolve(strict=True) for root in roots}
    if registry.exists():
        roots.update(Path(line) for line in registry.read_text().splitlines() if line)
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
    for root in sorted(roots):
        env = root / ".env"
        if not env.exists() or not hook_values(env):
            # Preserve all existing environment/secret lines and ownership.
            existed = env.exists()
            with env.open("a") as output:
                output.write(f"\n{HOOK_KEY}={HOOK}\n")
            if not existed and env.stat().st_uid == 0:
                info = root.stat()
                os.chown(env, info.st_uid, info.st_gid)
    registry.write_text("".join(str(root) + "\n" for root in sorted(roots)))
    registry.chmod(0o644)


if __name__ == "__main__":
    try:
        if len(sys.argv) > 2 and sys.argv[1] == "--install":
            install_hooks(sys.argv[3:], Path(sys.argv[2]))
        else:
            sys.exit(check_idle())
    except (OSError, ValueError) as error:
        if "--install" in sys.argv:
            print(str(error), file=sys.stderr)
        sys.exit(2)
