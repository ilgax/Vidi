"""Outbound host executor with local durable receipts and fixed command adapters."""

import argparse
import json
import os
import re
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

from . import (
    VERSION,
    configuration_preflight,
    database,
    database_policies,
    health_projection,
    log_capture,
    management_configuration,
    pool_budget,
    security_updates,
)
from .backup_reporting import read_verification
from .configuration import atomic_write, inventory, stage
from .configuration_observation import observe_containers
from .contracts import (
    CAPABILITIES,
    HOST_ROLES,
    RESULT_LIMIT,
    SERVICES,
    TAG,
    TIMERS,
    canonical,
    digest,
    redact,
    validate,
)
from .maintenance import MAINTENANCE_ACTIONS, HostMaintenance
from .operations_release import IDENTITY
from .release_reporting import read_releases
from .resource_usage import ResourceCollector
from .timers import BackupTimers


class Runner:
    def __init__(self, root: Path):
        self.root = root

    def run(self, arguments, *, timeout=30, env=None, pass_fds=(), stdout_only=False):
        """Bound output while draining it. Never put raw command output in a file."""
        lines = deque(maxlen=500)
        child = subprocess.Popen(
            arguments,
            cwd=self.root,
            env=env,
            stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL if stdout_only else subprocess.STDOUT,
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


# A top-level `relay:` service key in the active base Compose file.
RELAY_SERVICE = re.compile(r"^  relay:[ \t]*$", re.MULTILINE)


class Adapter:
    def __init__(self, root: Path, role: str, state: Path, runner=None):
        if role not in HOST_ROLES:
            raise ValueError("Unsupported host role")
        self.root, self.role, self.state = root.resolve(), role, state.resolve()
        self.runner = runner or Runner(self.root)
        self.state.mkdir(parents=True, exist_ok=True, mode=0o700)
        self.maintenance = HostMaintenance(self)
        self.resources = ResourceCollector(self.runner)
        self.input_file = None
        self.loaded_inputs = {}
        self.timers = BackupTimers(self)

    def _active_tag(self):
        marker = self.root / ".deploy/image-tag.env"
        if not marker.is_file() or not TAG.fullmatch(
            "v" + marker.read_text().strip().removeprefix("VIDI_IMAGE_TAG=")
        ):
            raise ValueError("An immutable active release image tag is required")

    def compose(self, *arguments):
        self._active_tag()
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

    def relay_in_base(self):
        """Whether the active release declares Relay in the base Compose file."""
        path = self.root / "docker-compose.yml"
        try:
            return path.is_file() and RELAY_SERVICE.search(path.read_text()) is not None
        except OSError:
            return False

    def relay_managed(self):
        """Whether the active release manages the Relay production service."""
        if self.relay_in_base():
            return True
        # Releases before the merge ran Relay as its own Compose project.
        path = self.root / "deploy/relay.compose.yml"
        try:
            return path.is_file() and "container_name: relay" in path.read_text()
        except OSError:
            return False

    def compose_for_service(self, service, *arguments):
        """Route service commands to the Compose project that owns the service.

        Relay is a base-project service; an active release from before the
        merge still owns it through its separate project. Keep this the single
        routing decision.
        """
        if service == "relay" and not self.relay_in_base():
            return self.relay_compose(*arguments)
        return self.compose(*arguments)

    def compose_for_logs(self, *arguments):
        service = arguments[-1] if arguments else ""
        return self.compose_for_service(service, *arguments)

    @staticmethod
    def _ps_rows(output):
        if len(output) > 1048576:
            raise ValueError("Service state is oversized")
        rows = (
            json.loads(output)
            if output.startswith("[")
            else [json.loads(line) for line in output.splitlines() if line.strip()]
        )
        if not isinstance(rows, list) or len(rows) > 200:
            raise ValueError("Invalid service state")
        return [row for row in rows if isinstance(row, dict)]

    @staticmethod
    def _combine_service_rows(rows):
        """Merge base and Relay project rows into one stable service set."""
        services, identities, combined = set(), set(), []
        for row in rows:
            service = row.get("Service")
            identity = row.get("ID")
            if service not in SERVICES or service in services:
                continue
            if identity and identity in identities:
                continue
            services.add(service)
            if identity:
                identities.add(identity)
            combined.append(
                {
                    key: row.get(key)
                    for key in ("Service", "State", "Health", "ExitCode")
                }
            )
        return combined

    def relay_compose(self, *arguments):
        self._active_tag()
        return [
            "docker",
            "compose",
            "--env-file",
            ".env",
            "--env-file",
            ".deploy/image-tag.env",
            "-f",
            "deploy/relay.compose.yml",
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
            ".deploy/maintenance-owner",
            ".deploy/initial-deployment.json",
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
        actions = ["diagnostics", "logs", "search_logs", "operations_configuration"]
        if self.role == "production" and not self.release():
            report = read_releases(self.root)
            attempt = report.get("latest") or {}
            if (
                report.get("state") in {"interrupted", "recovery_required"}
                and attempt.get("previous_release") is None
                and not report.get("last_success")
                and (self.root / ".deploy/current-bundle").is_symlink()
                and (self.root / "deploy/operations-lock.sh").is_file()
                and (self.root / "deploy/production/release-bundle.py").is_file()
            ):
                actions.append("reconcile")
        if self.role == "production" and self.release():
            actions += [
                "database",
                "database_policies",
                "configuration",
                "pool_budget",
                "reload_proxy",
                "repair_timer",
                "backup_inventory",
                "host_maintenance",
            ]
            if self.maintenance.system.info()["supported"]:
                actions.append("security_updates")
                if (self.root / "deploy/operations-lock.sh").is_file():
                    actions.append("refresh_security_updates")
            for action, script in {
                "backup": "deploy/run-backup.sh",
                "reconcile": "deploy/production/deploy.sh",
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
                if (self.root / ".deploy/current-bundle").is_symlink():
                    actions += [
                        "cancel_database_query",
                        "terminate_database_session",
                        "repair_database_policy",
                    ]
                    deploy = (self.root / "deploy/production/deploy.sh").read_text()
                    if "stage=database-capacity" in deploy and "app.database_capacity" in deploy:
                        actions.append("apply_pool_budget")
                    if self.maintenance.enabled():
                        actions += [
                            "restart_database",
                            "reboot_host",
                            "apply_security_updates",
                            "resume_host_maintenance",
                        ]
        elif (
            self.role == "verifier"
            and (self.root / "deploy/verify-backup.sh").is_file()
        ):
            actions += ["verify_backup", "repair_timer"]
        owner = self.root / ".deploy/maintenance-owner"
        if self.role == "production" and (owner.exists() or owner.is_symlink()):
            actions = [
                action
                for action in actions
                if action
                in {
                    "diagnostics",
                    "logs",
                    "search_logs",
                    "database",
                    "database_policies",
                    "configuration",
                    "operations_configuration",
                    "pool_budget",
                    "host_maintenance",
                    "security_updates",
                    "resume_host_maintenance",
                    # The executor must retain the admitted reboot capability while
                    # it resumes its receipt. Admission blocks a new maintenance ID.
                    "reboot_host",
                    "restart_database",
                    "apply_security_updates",
                }
            ]
        return actions

    @contextmanager
    def lock(self, *, maintenance_id=None):
        if os.name != "posix":
            raise ValueError("Host mutations require Linux")
        import fcntl

        path = (
            self.root / ".deploy/operations.lock"
            if self.role == "production"
            else self.state / "executor.lock"
        )
        path.parent.mkdir(parents=True, exist_ok=True)
        if path.is_symlink():
            raise ValueError("Invalid operations lock")
        with path.open("a") as handle:
            try:
                fcntl.flock(handle, fcntl.LOCK_EX | fcntl.LOCK_NB)
            except BlockingIOError as exc:
                # Admission has not reached a host command or changed host data.
                raise ValueError("Another host operation is running; inspect and retry when idle") from exc
            owner = self.root / ".deploy/maintenance-owner"
            if self.role == "production" and (owner.exists() or owner.is_symlink()):
                if (
                    owner.is_symlink()
                    or not owner.is_file()
                    or owner.stat().st_size > 33
                ):
                    raise ValueError("Invalid maintenance owner record")
                identity = owner.read_text().strip()
                from .maintenance import IDENTIFIER

                if not IDENTIFIER.fullmatch(identity) or identity != maintenance_id:
                    raise ValueError("Recover the existing host maintenance first")
            yield handle.fileno()

    def diagnostics(self):
        disk = shutil.disk_usage(self.root)
        data = {
            "executor_version": VERSION,
            "observed_at": time.time(),
            "release": self.release(),
            **({"operations_release": IDENTITY} if IDENTITY else {}),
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
        for name, observation in (
            ("cpu", self.resources.cpu()),
            ("docker_disk", self.resources.docker_disk()),
        ):
            if observation is not None:
                data[name] = observation
        if self.role == "verifier":
            data["backup_verification"] = read_verification(
                Path("/var/lib/vidi-backup-verifier")
            )
        if self.role == "production":
            data["releases"] = read_releases(self.root)
            data["host_maintenance"] = self.maintenance.status()
            rows, base_ok = [], True
            try:
                code, output = self.runner.run(
                    self.compose("ps", "--all", "--format", "json")
                )
                if code == 0:
                    rows.extend(self._ps_rows(output))
                else:
                    base_ok = False
            except (ValueError, OSError):
                base_ok = False
            if self.relay_managed():
                if not self.relay_in_base():
                    try:
                        code, output = self.runner.run(
                            self.relay_compose("ps", "--all", "--format", "json")
                        )
                        if code == 0:
                            rows.extend(self._ps_rows(output))
                    except (ValueError, OSError):
                        pass
                if not any(row.get("Service") == "relay" for row in rows):
                    # Relay is a first-class production service. A failed lookup
                    # keeps an unavailable record instead of silently omitting it.
                    rows.append(
                        {
                            "Service": "relay",
                            "State": None,
                            "Health": None,
                            "ExitCode": None,
                        }
                    )
            data["services"] = self._combine_service_rows(rows)
            data["service_probe"] = "ok" if base_ok else "unavailable"
            if base_ok:
                data["container_resources"] = self.resources.containers(rows)
        permitted = {
            "production": TIMERS[:3],
            "verifier": TIMERS[3:4],
        }[self.role]
        for timer in permitted:
            data["timers"].append(self.timers.inspect(timer))
        return data

    def execute(self, action, arguments, expected_revision):
        arguments = validate(action, arguments, self.role)
        if action not in self.capabilities():
            raise ValueError("Action is not enabled on this host")
        if action == "diagnostics":
            return {"data": self.diagnostics()}
        if action == "host_maintenance":
            return {"data": {"host_maintenance": self.maintenance.status()}}
        if action in {"security_updates", "refresh_security_updates"}:
            return security_updates.execute(
                self, refresh=action == "refresh_security_updates"
            )
        if action in MAINTENANCE_ACTIONS:
            return self.maintenance.execute(action, arguments, expected_revision)
        if action == "configuration":
            before = self.revision()
            data = inventory(
                self.root / ".env",
                observe_containers(self.runner, self.compose_for_service),
            )
            if before != self.revision():
                raise ValueError("Configuration changed during inspection; refresh it")
            return {"data": {**data, "host_revision": before}}
        if action == "operations_configuration":
            return {"data": management_configuration.executor(self)}
        if action == "pool_budget":
            with self.lock():
                return {"data": pool_budget.inspect(self, arguments["changes"])}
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
        if action == "search_logs":
            return log_capture.capture(
                self.runner, self.compose_for_logs, arguments, self.role
            )
        if action == "logs":
            service = arguments["service"]
            command = (
                self.compose_for_service(
                    service,
                    "logs",
                    "--no-color",
                    "--tail",
                    str(arguments["lines"]),
                    service,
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
        if action in {"database", "database_policies"}:
            revision = self.revision()
            inspector = database if action == "database" else database_policies
            data = inspector.inspect(self.runner, self.compose, self.state, revision)
            if revision != self.revision():
                raise ValueError(
                    "Host changed during database inspection; inspect again"
                )
            return {"data": data}
        with self.lock() as lock_fd:
            if CAPABILITIES[action].disruptive and expected_revision != self.revision():
                raise ValueError("Host changed since confirmation")
            env = dict(os.environ, VIDI_OPERATIONS_LOCK_FD=str(lock_fd))

            def run(command):
                return self.runner.run(
                    command, timeout=None, env=env, pass_fds=(lock_fd,)
                )

            if action in {
                "cancel_database_query",
                "terminate_database_session",
                "repair_database_policy",
            }:
                if read_releases(self.root)["state"] != "idle":
                    raise ValueError(
                        "Recover the deployment before database remediation"
                    )
                if action == "repair_database_policy":
                    return database_policies.repair(
                        self.runner,
                        self.compose,
                        self.state,
                        expected_revision,
                        arguments,
                    )
                return database.recover(
                    self.runner,
                    self.compose,
                    self.state,
                    expected_revision,
                    action,
                    arguments,
                )
            elif action in {
                "reconcile",
                "apply_configuration",
                "apply_pool_budget",
                "restore_configuration",
            }:
                release = self.release()
                bundled = (self.root / ".deploy/current-bundle").is_symlink()
                if not release and not (action == "reconcile" and bundled):
                    raise ValueError("No immutable active release")
                if action in {"apply_configuration", "apply_pool_budget"} and bundled:
                    report = read_releases(self.root)
                    if report["state"] != "idle":
                        raise ValueError(
                            "Recover the deployment before changing configuration"
                        )
                if action == "apply_pool_budget":
                    deploy = (self.root / "deploy/production/deploy.sh").read_text()
                    if not bundled or "stage=database-capacity" not in deploy or "app.database_capacity" not in deploy:
                        raise ValueError("The deployed release must support the database capacity gate")
                    arguments = {"changes": pool_budget.consume(self, arguments["inspection_id"])}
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
                    configuration_preflight.validate_candidate(self, candidate)
                    atomic_write(self.state / "before-restore.env", before_restore)
                    atomic_write(self.root / ".env", candidate)
                if action in {"apply_configuration", "apply_pool_budget"}:
                    previous, candidate = stage(
                        self.root / ".env", arguments["changes"]
                    )
                    configuration_preflight.validate_candidate(self, candidate, arguments["changes"])
                    # Retain protected recovery material before changing runtime values.
                    atomic_write(self.state / "previous.env", previous)
                    atomic_write(self.root / ".env", candidate)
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
                if action == "apply_pool_budget" and code == 0:
                    return pool_budget.verify_applied(self, arguments["changes"])
            elif action == "backup":
                code, output = run(["bash", "deploy/run-backup.sh", "scheduled"])
            elif action == "verify_backup":
                # The unit owns its existing verifier lock and disposable-volume
                # cleanup. Bypassing it could tear down a scheduled restore test.
                code, output = run(["systemctl", "start", "vidi-backup-verify.service"])
            elif action == "reload_proxy":
                code, output = run(self.compose("exec", "-T", "proxy", "nginx", "-t"))
                if code == 0:
                    code, output = run(
                        self.compose("exec", "-T", "proxy", "nginx", "-s", "reload")
                    )
            elif action == "repair_timer":
                return self.timers.repair(
                    arguments["timer"], arguments["timer_revision"], run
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
        adapter.loaded_inputs = {"origin": url, "host_id": host_id, "token": True}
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
        result = response.json()
        if (
            getattr(self.adapter, "role", None) == "production"
            and result.get("health_projection") is not None
        ):
            try:
                health_projection.publish_projection(
                    self.adapter.root, result["health_projection"]
                )
            except (OSError, ValueError, TypeError):
                # Alert transport must never interrupt an admitted host action.
                # The last file keeps its source time and becomes unavailable.
                pass
        return result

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
                if status == "running" and not (
                    action in MAINTENANCE_ACTIONS
                    and self.adapter.maintenance.can_continue(
                        action, arguments, operation["expected_revision"]
                    )
                ):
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
        if status == "running":
            stop = threading.Event()

            def heartbeat():
                while not stop.wait(20):
                    try:
                        progress = {"message": "Host operation running"}
                        if action in MAINTENANCE_ACTIONS:
                            progress["data"] = {
                                "host_maintenance": self.adapter.maintenance.status()
                            }
                        self.post(
                            path,
                            {
                                "receipt": operation["receipt"],
                                "status": "running",
                                "result": progress,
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
                status = (
                    "unknown"
                    if result.get("outcome_unknown")
                    else "running"
                    if result.get("maintenance_pending")
                    else "succeeded"
                    if result.get("exit_code", 0) == 0
                    else "failed"
                )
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
        # Normalize both new results and receipts retained by older executors.
        # Never rerun a completed command to repair an oversized delivery.
        if action == "search_logs":
            result = log_capture.bounded(result)
        if len(canonical(result)) > RESULT_LIMIT:
            status, result = (
                "unknown",
                {
                    "message": "Operation result exceeded the delivery limit; reconcile host state before another mutation",
                    "result_omitted": True,
                },
            )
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
    adapter.input_file = Path(args.config)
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
