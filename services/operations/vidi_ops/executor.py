"""Outbound host executor with local durable receipts and fixed command adapters."""

import argparse
import json
import os
import shutil
import sqlite3
import subprocess
import threading
import time
from collections import deque
from contextlib import contextmanager
from pathlib import Path
from urllib.parse import urlsplit

import httpx

from . import VERSION
from .backup_reporting import read_verification
from .configuration import atomic_write, inventory, stage
from .contracts import (
    CAPABILITIES,
    SERVICES,
    TAG,
    TIMERS,
    canonical,
    digest,
    redact,
    validate,
)
from .release_reporting import read_releases


class Runner:
    def __init__(self, root: Path):
        self.root = root

    def run(self, arguments, *, timeout=30, env=None, pass_fds=()):
        """Bound output while draining it. Never put raw command output in a file."""
        lines = deque(maxlen=500)
        child = subprocess.Popen(
            arguments,
            cwd=self.root,
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            pass_fds=pass_fds if os.name == "posix" else (),
        )

        def drain():
            pending = b""
            oversized = False
            while chunk := child.stdout.read(4096):
                pending += chunk
                while b"\n" in pending:
                    line, pending = pending.split(b"\n", 1)
                    lines.append(
                        "[oversized log line omitted]"
                        if oversized or len(line) > 4096
                        else line.decode(errors="replace")
                    )
                    oversized = False
                if len(pending) > 4096:
                    oversized = True
                    pending = b""
            if pending:
                lines.append(
                    "[oversized log line omitted]"
                    if oversized
                    else pending.decode(errors="replace")
                )

        thread = threading.Thread(target=drain, daemon=True)
        thread.start()
        try:
            code = child.wait(timeout=timeout)
        except subprocess.TimeoutExpired:
            # Only read-only commands are timed out here. Mutations pass timeout=None.
            child.kill()
            child.wait()
            code = 124
        thread.join(timeout=5)
        return code, "\n".join(lines)[-65536:]


class Adapter:
    def __init__(self, root: Path, role: str, state: Path, runner=None):
        self.root, self.role, self.state = root.resolve(), role, state.resolve()
        self.runner = runner or Runner(self.root)
        self.state.mkdir(parents=True, exist_ok=True, mode=0o700)

    def compose(self, *arguments):
        marker = self.root / ".deploy/image-tag.env"
        if not marker.is_file() or not TAG.fullmatch(
            "v" + marker.read_text().strip().removeprefix("VIDI_IMAGE_TAG=")
        ):
            raise ValueError("An immutable active release image tag is required")
        return [
            "docker",
            "compose",
            "--env-file",
            ".env",
            "--env-file",
            ".deploy/image-tag.env",
            "-f",
            "docker-compose.yml",
            *arguments,
        ]

    def release(self):
        path = self.root / ".deploy/active-release"
        value = path.read_text().strip() if path.is_file() else ""
        return value if TAG.fullmatch(value) else None

    def revision(self):
        # Includes config content without exposing it and deployment bundle identities.
        files = [
            ".env",
            ".deploy/active-release",
            ".deploy/image-tag.env",
            "docker-compose.yml",
            "deploy/production/deploy.sh",
            "deploy/production/release-bundle.py",
            ".deploy/db-revision",
            ".deploy/recovery-required",
            ".deploy/bundle-attempt.json",
        ]
        return digest(
            {
                **{
                    name: digest((self.root / name).read_text())
                    if (self.root / name).is_file()
                    else None
                    for name in files
                },
                **{
                    name: os.readlink(self.root / name)
                    if (self.root / name).is_symlink()
                    else None
                    for name in (".deploy/current-bundle", ".deploy/previous-bundle")
                },
            }
        )

    def capabilities(self):
        actions = ["diagnostics", "logs"]
        if self.role == "production" and self.release():
            actions += [
                "database",
                "configuration",
                "reload_proxy",
                "repair_timer",
                "backup_inventory",
            ]
            for action, script in {
                "backup": "deploy/run-backup.sh",
                "reconcile": "deploy/production/deploy.sh",
                "sync_certificates": "deploy/sync-proxy-certificates.sh",
            }.items():
                if (self.root / script).is_file():
                    actions.append(action)
            # Applying runtime configuration requires the shared-lock-aware deployment bundle.
            if (
                self.root / "deploy/operations-lock.sh"
            ).is_file() and "reconcile" in actions:
                actions.append("apply_configuration")
                if (self.state / "previous.env").is_file():
                    actions.append("restore_configuration")
            if shutil.which("certbot") and "sync_certificates" in actions:
                actions.append("renew_certificates")
        elif self.role == "runner":
            if Path("/usr/local/lib/vidi/runner-maintenance.sh").is_file():
                actions += ["runner_maintenance", "repair_timer"]
        elif (
            self.role == "verifier"
            and (self.root / "deploy/verify-backup.sh").is_file()
        ):
            actions += ["verify_backup", "repair_timer"]
        return actions

    @contextmanager
    def lock(self):
        if os.name != "posix":
            raise ValueError("Host mutations require Linux")
        import fcntl

        path = (
            self.root / ".deploy/operations.lock"
            if self.role == "production"
            else self.state / "executor.lock"
        )
        path.parent.mkdir(parents=True, exist_ok=True)
        with path.open("a") as handle:
            fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            yield handle.fileno()

    def diagnostics(self):
        disk = shutil.disk_usage(self.root)
        data = {
            "executor_version": VERSION,
            "observed_at": time.time(),
            "release": self.release(),
            "recovery_required": (self.root / ".deploy/recovery-required").is_file(),
            "disk": {"total": disk.total, "free": disk.free, "used": disk.used},
            "services": [],
            "timers": [],
        }
        if hasattr(os, "getloadavg"):
            data["load"] = list(os.getloadavg())
        if Path("/proc/meminfo").is_file():
            fields = dict(
                line.split(":", 1)
                for line in Path("/proc/meminfo").read_text().splitlines()
            )
            data["memory"] = {
                key: int(fields[key].split()[0]) * 1024
                for key in ("MemTotal", "MemAvailable", "SwapTotal", "SwapFree")
                if key in fields
            }
        if hasattr(os, "statvfs"):
            stat = os.statvfs(self.root)
            data["inodes"] = {"total": stat.f_files, "free": stat.f_favail}
        if self.role == "verifier":
            data["backup_verification"] = read_verification(
                Path("/var/lib/vidi-backup-verifier")
            )
        if self.role == "production":
            data["releases"] = read_releases(self.root)
            try:
                code, output = self.runner.run(
                    self.compose("ps", "--all", "--format", "json")
                )
                rows = (
                    json.loads(output)
                    if output.startswith("[")
                    else [json.loads(line) for line in output.splitlines()]
                )
                data["services"] = (
                    [
                        {
                            key: row.get(key)
                            for key in ("Service", "State", "Health", "ExitCode")
                        }
                        for row in rows
                        if row.get("Service") in SERVICES
                    ]
                    if code == 0
                    else []
                )
                data["service_probe"] = "ok" if code == 0 else "unavailable"
            except (ValueError, OSError):
                data["service_probe"] = "unavailable"
        permitted = {
            "production": TIMERS[:3],
            "runner": TIMERS[4:],
            "verifier": TIMERS[3:4],
        }[self.role]
        for timer in permitted:
            try:
                code, output = self.runner.run(
                    [
                        "systemctl",
                        "show",
                        timer,
                        "--property=ActiveState,UnitFileState,NextElapseUSecRealtime",
                    ],
                    timeout=5,
                )
                data["timers"].append(
                    {"name": timer, "available": code == 0, "status": redact(output)}
                )
            except OSError:
                data["timers"].append({"name": timer, "available": False})
        return data

    def execute(self, action, arguments, expected_revision):
        arguments = validate(action, arguments, self.role)
        if action not in self.capabilities():
            raise ValueError("Action is not enabled on this host")
        if action == "diagnostics":
            return {"data": self.diagnostics()}
        if action == "configuration":
            before = self.revision()
            data = inventory(self.root / ".env")
            if before != self.revision():
                raise ValueError("Configuration changed during inspection; refresh it")
            return {"data": {**data, "host_revision": before}}
        if action == "backup_inventory":
            code, output = self.runner.run(
                self.compose(
                    "run", "--rm", "--no-deps", "backup", "backupctl", "inventory"
                ),
                timeout=120,
            )
            return {
                "exit_code": code,
                "data": json.loads(output) if code == 0 else None,
                "output": ""
                if code == 0
                else "Backup inventory is unavailable; verify the backup image and R2 configuration",
            }
        if action == "logs":
            service = arguments["service"]
            command = (
                self.compose(
                    "logs", "--no-color", "--tail", str(arguments["lines"]), service
                )
                if service in SERVICES
                else [
                    "journalctl",
                    "--no-pager",
                    "--output=short-iso",
                    "--lines",
                    str(arguments["lines"]),
                    "--unit",
                    service.replace(".timer", ".service"),
                ]
            )
            code, output = self.runner.run(command)
            return {"exit_code": code, "output": redact(output)}
        if action == "database":
            sql = """SELECT json_build_object('max_connections',current_setting('max_connections')::int,
              'reserved',current_setting('superuser_reserved_connections')::int,
              'connections',(SELECT count(*) FROM pg_stat_activity WHERE backend_type='client backend'),
              'applications',(SELECT json_agg(a) FROM (SELECT application_name,state,count(*) connections,
                max(EXTRACT(EPOCH FROM (now()-xact_start))) transaction_age_seconds,
                count(*) FILTER (WHERE wait_event_type='Lock') lock_waits
                FROM pg_stat_activity WHERE backend_type='client backend' GROUP BY application_name,state) a),
              'databases',(SELECT json_agg(a) FROM (SELECT datname,pg_database_size(oid) bytes FROM pg_database WHERE NOT datistemplate) a));"""
            # Fixed shell body uses the container's own credentials; no client-controlled SQL or shell.
            code, output = self.runner.run(
                self.compose(
                    "exec",
                    "-T",
                    "postgres",
                    "sh",
                    "-c",
                    'exec psql -X -A -t -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -c "$1"',
                    "vidi-operations",
                    sql,
                )
            )
            return {
                "exit_code": code,
                "data": json.loads(output) if code == 0 else None,
                "output": "" if code == 0 else "Database capacity probe failed",
            }
        with self.lock() as lock_fd:
            if CAPABILITIES[action].disruptive and expected_revision != self.revision():
                raise ValueError("Host changed since confirmation")
            env = dict(os.environ, VIDI_OPERATIONS_LOCK_FD=str(lock_fd))

            def run(command):
                return self.runner.run(
                    command, timeout=None, env=env, pass_fds=(lock_fd,)
                )

            if action in {"reconcile", "apply_configuration", "restore_configuration"}:
                release = self.release()
                if not release:
                    raise ValueError("No immutable active release")
                bundled = (self.root / ".deploy/current-bundle").is_symlink()
                if action == "apply_configuration" and bundled:
                    report = read_releases(self.root)
                    if report["state"] != "idle":
                        raise ValueError(
                            "Recover the deployment before changing configuration"
                        )
                command = (
                    [
                        "python3",
                        "deploy/production/release-bundle.py",
                        "reconcile",
                        "--root",
                        str(self.root),
                    ]
                    if bundled
                    else ["bash", "deploy/production/deploy.sh", release]
                )
                if not bundled and (self.root / ".deploy/recovery-required").exists():
                    raise ValueError("Recovery requires a saved release bundle")
                previous = None
                if action == "restore_configuration":
                    candidate = (self.state / "previous.env").read_bytes()
                    before_restore = (self.root / ".env").read_bytes()
                    atomic_write(self.state / "before-restore.env", before_restore)
                    atomic_write(self.root / ".env", candidate)
                    code, _ = run(self.compose("config", "--quiet"))
                    if code:
                        atomic_write(self.root / ".env", before_restore)
                        raise ValueError(
                            "Saved configuration is invalid; original file retained"
                        )
                if action == "apply_configuration":
                    previous, candidate = stage(
                        self.root / ".env", arguments["changes"]
                    )
                    # Retain protected recovery material before changing runtime values.
                    atomic_write(self.state / "previous.env", previous)
                    atomic_write(self.root / ".env", candidate)
                    code, _ = run(self.compose("config", "--quiet"))
                    if code:
                        atomic_write(self.root / ".env", previous)
                        raise ValueError("Candidate Compose configuration is invalid")
                code, output = run(command)
                if code and previous is not None:
                    atomic_write(self.root / ".env", previous)
                    # Recover through the exact deployment gates, never a blanket Compose up.
                    recovery_code, recovery_output = run(command)
                    return {
                        "exit_code": code,
                        "configuration_restored": True,
                        "recovery_exit_code": recovery_code,
                        "output": redact(output + "\n" + recovery_output),
                    }
            elif action == "backup":
                code, output = run(["bash", "deploy/run-backup.sh", "scheduled"])
            elif action == "verify_backup":
                # The unit owns its existing verifier lock and disposable-volume
                # cleanup. Bypassing it could tear down a scheduled restore test.
                code, output = run(["systemctl", "start", "vidi-backup-verify.service"])
            elif action == "sync_certificates":
                code, output = run(["bash", "deploy/sync-proxy-certificates.sh"])
            elif action == "renew_certificates":
                code, output = run(["certbot", "renew", "--non-interactive"])
                if code == 0:
                    code, output = run(["bash", "deploy/sync-proxy-certificates.sh"])
            elif action == "reload_proxy":
                code, output = run(self.compose("exec", "-T", "proxy", "nginx", "-t"))
                if code == 0:
                    code, output = run(
                        self.compose("exec", "-T", "proxy", "nginx", "-s", "reload")
                    )
            elif action == "repair_timer":
                code, output = run(["systemctl", "enable", "--now", arguments["timer"]])
            elif action == "runner_maintenance":
                # systemd and the existing watchdog own all runner admission and prune locks.
                code, output = run(
                    ["systemctl", "start", "vidi-runner-maintenance.service"]
                )
            else:
                raise ValueError("No executor adapter exists for this action")
            return {"exit_code": code, "output": redact(output)}


class Executor:
    def __init__(
        self, adapter: Adapter, url: str, host_id: str, token: str, transport=None
    ):
        parsed = urlsplit(url)
        if (
            parsed.scheme != "https"
            or parsed.username
            or parsed.query
            or parsed.fragment
            or parsed.path not in {"", "/"}
        ):
            raise ValueError("Executor requires an exact HTTPS management origin")
        if len(token) < 32:
            raise ValueError("Host identity is too short")
        self.adapter, self.host_id = adapter, host_id
        self.client = httpx.Client(
            base_url=url.rstrip("/"),
            headers={"Authorization": "Bearer " + token},
            timeout=15,
            follow_redirects=False,
            trust_env=False,
            transport=transport,
        )
        self.ledger = adapter.state / "receipts.sqlite"
        with sqlite3.connect(self.ledger) as connection:
            connection.execute(
                "CREATE TABLE IF NOT EXISTS receipts(id TEXT PRIMARY KEY,fingerprint TEXT NOT NULL,status TEXT NOT NULL,result TEXT NOT NULL)"
            )

    def post(self, path, data=None):
        response = self.client.post(
            f"/ops/api/hosts/{self.host_id}/{path}", json=data or {}
        )
        response.raise_for_status()
        return response.json()

    def once(self):
        self.post(
            "observation",
            {
                "revision": self.adapter.revision(),
                "observation": self.adapter.diagnostics(),
                "capabilities": self.adapter.capabilities(),
            },
        )
        operation = self.post("claim")["operation"]
        if operation is None:
            return
        if operation["host"] != self.host_id:
            raise ValueError("Operation targets a different host")
        action = operation["action"]
        arguments = validate(
            action, json.loads(operation["arguments"]), self.adapter.role
        )
        expected = digest(
            [self.host_id, action, arguments, operation["expected_revision"]]
        )
        if expected != operation["fingerprint"]:
            raise ValueError("Operation fingerprint does not match its arguments")
        with sqlite3.connect(self.ledger) as connection:
            connection.execute("BEGIN IMMEDIATE")
            receipt = connection.execute(
                "SELECT fingerprint,status,result FROM receipts WHERE id=?",
                (operation["id"],),
            ).fetchone()
            if receipt:
                if receipt[0] != expected:
                    raise ValueError("Operation identity was reused")
                status, result = receipt[1], json.loads(receipt[2])
                if status == "running":
                    status, result = (
                        "unknown",
                        {
                            "message": "Executor interrupted; reconcile observed host state before another mutation"
                        },
                    )
            else:
                if (
                    operation["expires"] < time.time()
                    or operation["created"] > time.time() + 30
                ):
                    status, result = (
                        "failed",
                        {"message": "Operation expired or clock is invalid"},
                    )
                else:
                    status, result = "running", {}
                connection.execute(
                    "INSERT INTO receipts VALUES(?,?,?,?)",
                    (operation["id"], expected, status, canonical(result)),
                )
        path = f"operations/{operation['id']}"
        if status == "running" and receipt is None:
            stop = threading.Event()

            def heartbeat():
                while not stop.wait(20):
                    try:
                        self.post(
                            path,
                            {
                                "receipt": operation["receipt"],
                                "status": "running",
                                "result": {"message": "Host operation running"},
                            },
                        )
                    except httpx.HTTPError:
                        pass  # Continue admitted work, persist result locally, and resend after reconnect.

            worker = threading.Thread(target=heartbeat, daemon=True)
            worker.start()
            try:
                result = self.adapter.execute(
                    action, arguments, operation["expected_revision"]
                )
                status = "succeeded" if result.get("exit_code", 0) == 0 else "failed"
            except ValueError as exc:
                status, result = "failed", {"message": redact(str(exc))}
            except Exception:  # noqa: BLE001 - persist uncertainty across any executor failure.
                status, result = (
                    "unknown",
                    {
                        "message": "Executor failed during the operation; inspect host state before recovery"
                    },
                )
            finally:
                stop.set()
                worker.join(timeout=20)
            with sqlite3.connect(self.ledger) as connection:
                connection.execute(
                    "UPDATE receipts SET status=?,result=? WHERE id=?",
                    (status, canonical(result), operation["id"]),
                )
        self.post(
            path, {"receipt": operation["receipt"], "status": status, "result": result}
        )


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--config", required=True)
    args = parser.parse_args()
    config = json.loads(Path(args.config).read_text())
    adapter = Adapter(Path(config["root"]), config["role"], Path(config["state"]))
    executor = Executor(adapter, config["origin"], config["host_id"], config["token"])
    # A second executor must not turn a running receipt into an unknown result.
    import fcntl

    with (adapter.state / "process.lock").open("a") as handle:
        fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
        while True:
            try:
                executor.once()
            except (httpx.HTTPError, OSError, ValueError):
                print(
                    "Operations poll failed; retrying with existing receipts",
                    flush=True,
                )
            time.sleep(20)


if __name__ == "__main__":
    main()
