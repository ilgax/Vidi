"""Durable Ubuntu host maintenance, with ordered recovery after reboot."""

import importlib.util
import json
import os
import platform
import re
import time
from pathlib import Path
from typing import Literal

from pydantic import BaseModel, ConfigDict, Field, model_validator

from .configuration import atomic_write
from .contracts import LEGACY_SERVICES, SERVICES, canonical, digest
from .release_reporting import read_releases
from .ubuntu_apt_guard import coordination, show_command

MAINTENANCE_ACTIONS = {
    "restart_database",
    "reboot_host",
    "apply_security_updates",
    "resume_host_maintenance",
}
IDENTIFIER = re.compile(r"[a-f0-9]{32}\Z")
BOOT_ID = re.compile(r"[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}\Z")
REBOOT_WAIT = 180
CONTAINER_FORMAT = (
    '{"id":{{json .Id}},"image":{{json .Image}},'
    '"restart":{{json .HostConfig.RestartPolicy.Name}},'
    '"running":{{json .State.Running}},"exit_code":{{json .State.ExitCode}},'
    '"oom_killed":{{json .State.OOMKilled}}}'
)
POSTGRES_HEALTH_FORMAT = (
    '{"id":{{json .Id}},"image":{{json .Image}},'
    '"running":{{json .State.Running}},"paused":{{json .State.Paused}},'
    '"restarting":{{json .State.Restarting}},'
    '"health":{{if .State.Health}}{{json .State.Health.Status}}{{else}}null{{end}}}'
)


class Record(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)


class Container(Record):
    id: str = Field(pattern=r"^[a-f0-9]{64}$")
    image: str = Field(pattern=r"^sha256:[a-f0-9]{64}$")
    restart: Literal["unless-stopped"]
    running: bool
    exit_code: int = Field(ge=0, le=255)
    oom_killed: bool


class PostgresHealth(Record):
    id: str = Field(pattern=r"^[a-f0-9]{64}$")
    image: str = Field(pattern=r"^sha256:[a-f0-9]{64}$")
    running: bool
    paused: bool
    restarting: bool
    health: Literal["starting", "healthy", "unhealthy"]


class DatabaseProcess(Record):
    started: str = Field(pattern=r"^[1-9][0-9]{0,17}$")
    recovery: Literal[False]


class StartWindow(Record):
    opens: float = Field(gt=0, le=4102444800)
    closes: float = Field(gt=0, le=4102444800)

    @model_validator(mode="after")
    def bounded(self):
        if not 0 < self.closes - self.opens <= 10800:
            raise ValueError("A maintenance start window must be at most three hours")
        return self


class Receipt(Record):
    id: str = Field(pattern=r"^[a-f0-9]{32}$")
    fingerprint: str = Field(pattern=r"^[a-f0-9]{64}$")
    recovery_fingerprint: str | None = Field(default=None, pattern=r"^[a-f0-9]{64}$")
    kind: Literal["reboot", "security_updates", "database_restart"] = "reboot"
    database_started_before: str | None = Field(
        default=None, pattern=r"^[1-9][0-9]{0,17}$"
    )
    database_restart_confirmed: bool = False
    package_fingerprint: str | None = Field(default=None, pattern=r"^[a-f0-9]{64}$")
    package_count: int | None = Field(default=None, ge=1, le=300)
    package_started: bool = False
    drain_started: bool = False
    package_cleanup: Literal["complete", "unavailable"] | None = None
    window: StartWindow | None = None
    window_skipped: bool = False
    package_stage: (
        Literal["prepared", "installing", "installed", "recovery_required"] | None
    ) = None
    release: str = Field(pattern=r"^v[0-9]+\.[0-9]+\.[0-9]+$")
    bundle: str = Field(pattern=r"^[a-f0-9]{64}$")
    boot_before: str = Field(pattern=r"^[a-f0-9-]{36}$")
    boot_after: str | None = Field(default=None, pattern=r"^[a-f0-9-]{36}$")
    created: float
    updated: float
    stage: Literal[
        "preparing",
        "backup",
        "draining",
        "updating",
        "awaiting_reboot",
        "restoring",
        "ready",
        "recovery_required",
    ]
    containers: dict[str, Container] = Field(max_length=7)
    backup: dict | None = None
    reboot_requested_at: float | None = None
    local_completed_at: float | None = None
    reboot_confirmed: bool = False
    failure: str | None = Field(default=None, max_length=200)


def validate_arguments(arguments, *, updates=False, allow_window=False):
    required = (
        {"maintenance_id", "package_fingerprint"} if updates else {"maintenance_id"}
    )
    if (
        not isinstance(arguments, dict)
        or set(arguments) - ({"window"} if allow_window else set()) != required
        or not isinstance(arguments["maintenance_id"], str)
        or not IDENTIFIER.fullmatch(arguments["maintenance_id"])
    ):
        raise ValueError("A unique maintenance identity is required")
    if updates and (
        not isinstance(arguments["package_fingerprint"], str)
        or not re.fullmatch(r"[a-f0-9]{64}", arguments["package_fingerprint"])
    ):
        raise ValueError("A reviewed package fingerprint is required")
    result = dict(arguments)
    if "window" in arguments:
        result["window"] = StartWindow.model_validate(arguments["window"]).model_dump()
    return result


class System:
    def info(self):
        try:
            release = platform.freedesktop_os_release()
            supported = (
                release.get("ID") == "ubuntu" and release.get("VERSION_ID") == "24.04"
            )
            boot = Path("/proc/sys/kernel/random/boot_id").read_text().strip()
            if not BOOT_ID.fullmatch(boot):
                raise ValueError()
            return {
                "supported": supported,
                "os": "Ubuntu 24.04" if supported else "unsupported",
                "boot_id": boot,
                "reboot_required": Path("/var/run/reboot-required").exists(),
            }
        except (OSError, ValueError):
            return {"supported": False, "os": "unavailable", "reboot_required": None}


class HostMaintenance:
    def __init__(self, adapter, system=None, clock=time.time):
        self.adapter = adapter
        self.system, self.clock = system or System(), clock
        self.path = adapter.state / "host-maintenance.json"
        self.owner = adapter.root / ".deploy/maintenance-owner"

    def read(self):
        if self.path.is_symlink():
            raise ValueError("Invalid maintenance receipt")
        if not self.path.exists():
            return None
        if not self.path.is_file() or self.path.stat().st_size > 16384:
            raise ValueError("Invalid maintenance receipt")
        receipt = Receipt.model_validate_json(self.path.read_bytes()).model_dump()
        if set(receipt["containers"]) != set(SERVICES):
            if set(receipt["containers"]) == set(LEGACY_SERVICES):
                # A pre-Relay receipt has no Relay identity and cannot be resumed
                # safely after upgrade. Require an explicit recovery review rather
                # than fabricating a Relay container identity.
                raise ValueError(
                    "Pre-Relay maintenance receipt requires a fresh recovery review"
                )
            raise ValueError("Incomplete container identities in maintenance receipt")
        return receipt

    def save(self, receipt, stage=None, **values):
        receipt.update(values, updated=self.clock())
        if stage is not None:
            receipt["stage"] = stage
        parsed = Receipt.model_validate(receipt).model_dump()
        atomic_write(self.path, canonical(parsed).encode())

    def can_continue(self, action, arguments, expected_revision):
        """Resume only an admitted, durable workflow, never an arbitrary command."""
        try:
            arguments = validate_arguments(
                arguments,
                updates=action == "apply_security_updates",
                allow_window=action != "resume_host_maintenance",
            )
            receipt = self.read()
            key = (
                "recovery_fingerprint"
                if action == "resume_host_maintenance"
                else "fingerprint"
            )
            return bool(
                action in MAINTENANCE_ACTIONS
                and receipt
                and receipt["id"] == arguments["maintenance_id"]
                and receipt[key] == digest([action, arguments, expected_revision])
                and receipt["stage"] != "recovery_required"
            )
        except (ValueError, OSError):
            return False

    def status(self):
        info = self.system.info()
        if info["supported"]:
            info["update_coordination"] = self.update_coordination()
            info["scheduling_supported"] = info["update_coordination"] == "ready"
        try:
            receipt = self.read()
            if receipt:
                # Container identities and the retained backup validator payload
                # are local recovery inputs, not configuration readback.
                info["current"] = {
                    key: receipt[key]
                    for key in (
                        "id",
                        "release",
                        "created",
                        "updated",
                        "stage",
                        "reboot_requested_at",
                        "local_completed_at",
                        "reboot_confirmed",
                        "database_restart_confirmed",
                        "failure",
                        "kind",
                        "package_count",
                        "package_stage",
                        "package_cleanup",
                        "window_skipped",
                    )
                }
                if receipt["backup"]:
                    info["current"]["backup_snapshot"] = receipt["backup"][
                        "snapshot_key"
                    ]
            elif self.owner.exists() or self.owner.is_symlink():
                info["receipt_unavailable"] = True
        except (OSError, ValueError, KeyError):
            info["receipt_unavailable"] = True
        return info

    def enabled(self):
        if not self.system.info()["supported"]:
            return False
        if self.update_coordination() != "ready":
            return False
        # Both the deploy/bundle and scheduled backup entry points must support
        # durable maintenance admission before offering a remote reboot.
        try:
            for name in (
                "deploy/operations-lock.sh",
                "deploy/production/release-bundle.py",
            ):
                if "VIDI_MAINTENANCE_ID" not in (self.adapter.root / name).read_text():
                    return False
            if (
                "verify-runtime"
                not in (
                    self.adapter.root / "deploy/production/release-bundle.py"
                ).read_text()
            ):
                return False
            return (
                "maintenance)"
                in (self.adapter.root / "deploy/run-backup.sh").read_text()
            )
        except OSError:
            return False

    def update_coordination(self):
        try:
            state = coordination(
                *self.adapter.runner.run(show_command(), stdout_only=True)
            )
            if state == "unavailable":
                return state
            code, output = self.adapter.runner.run(
                [
                    "/usr/bin/python3",
                    str(Path(__file__).with_name("ubuntu_apt_guard.py").resolve()),
                    "policy",
                ],
                stdout_only=True,
            )
            return (
                state
                if code == 0 and output.strip() == '{"safe":true}'
                else "unavailable"
            )
        except (OSError, ValueError):
            return "unavailable"

    WRITER_SERVICES = tuple(
        name for name in SERVICES if name not in {"postgres", "relay"}
    )

    def stop_writers(self, run):
        # Normal application services first, then Relay through the Compose
        # project that owns it, so every writer is stopped before PostgreSQL.
        code, _ = run(
            self.adapter.compose("stop", "--timeout", "60", *self.WRITER_SERVICES)
        )
        if code:
            raise ValueError("Writer shutdown failed; reboot was not requested")
        code, _ = run(
            self.adapter.compose_for_service("relay", "stop", "--timeout", "60", "relay")
        )
        if code:
            raise ValueError("Relay shutdown failed; reboot was not requested")

    def stop_postgres(self, run, message="PostgreSQL shutdown failed; reboot was not requested"):
        code, _ = run(self.adapter.compose("stop", "--timeout", "120", "postgres"))
        if code:
            raise ValueError(message)

    def containers(self, names=SERVICES):
        result = {}
        for service in names:
            code, output = self.adapter.runner.run(
                self.adapter.compose_for_service(
                    service, "ps", "--all", "--quiet", service
                )
            )
            identity = output.strip()
            if code or not re.fullmatch(r"[a-f0-9]{12,64}", identity):
                raise ValueError(
                    "All seven deployed containers must be present for maintenance"
                )
            code, output = self.adapter.runner.run(
                ["docker", "inspect", "--format", CONTAINER_FORMAT, identity]
            )
            if code:
                raise ValueError("Container maintenance prerequisites are unavailable")
            result[service] = Container.model_validate_json(output).model_dump()
            if not result[service]["id"].startswith(identity):
                raise ValueError("Container identity changed during inspection")
        return result

    def check_containers(
        self, receipt, *, postgres_only=False, writers_only=False, stopped=False
    ):
        names = (
            ("postgres",)
            if postgres_only
            else tuple(
                name for name in SERVICES if not writers_only or name != "postgres"
            )
        )
        current = self.containers(names)
        for service in names:
            old, new = receipt["containers"][service], current[service]
            if old["id"] != new["id"] or old["image"] != new["image"]:
                raise ValueError(
                    "Maintenance container identity changed; recovery needs review"
                )
            if stopped and new["running"]:
                raise ValueError("A container is still running; maintenance is blocked")
            if (
                stopped
                and service == "postgres"
                and (new["exit_code"] != 0 or new["oom_killed"])
            ):
                raise ValueError(
                    "PostgreSQL did not stop cleanly; maintenance is blocked"
                )

    def database_process(self):
        from .database import command

        code, output = self.adapter.runner.run(
            command(
                self.adapter.compose,
                "SELECT json_build_object('started', "
                "(extract(epoch FROM pg_postmaster_start_time())*1000000)::bigint::text, "
                "'recovery', pg_is_in_recovery());",
            ),
            timeout=15,
            stdout_only=True,
        )
        if code or len(output) > 256:
            raise ValueError("Database startup evidence is unavailable")
        return DatabaseProcess.model_validate_json(output).started

    def fresh_backup(self, run, receipt):
        root = self.adapter.root
        revision = (root / ".deploy/db-revision").read_text().strip()
        started = int(self.clock())
        code, output = run(
            [
                "flock",
                "--nonblock",
                "/run/lock/vidi-backup.lock",
                "bash",
                "deploy/run-backup.sh",
                "maintenance",
            ],
            stdout_only=True,
        )
        if code:
            raise ValueError(
                "Fresh physical backup failed; host interruption was blocked"
            )
        spec = importlib.util.spec_from_file_location(
            "vidi_maintenance_backup_receipt",
            root / "deploy/production/backup-receipt.py",
        )
        validator = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(validator)
        try:
            return validator.validate(
                output.encode(),
                receipt["release"],
                revision,
                started,
                int(self.clock()),
            )
        except (ValueError, KeyError, TypeError) as error:
            raise ValueError(
                "Fresh backup evidence is invalid; host interruption was blocked"
            ) from error

    def postgres_health(self, receipt, *, timeout=30):
        saved = receipt["containers"]["postgres"]
        code, output = self.adapter.runner.run(
            ["docker", "inspect", "--format", POSTGRES_HEALTH_FORMAT, saved["id"]],
            timeout=timeout,
            stdout_only=True,
        )
        if code:
            raise ValueError("PostgreSQL health evidence is unavailable")
        current = PostgresHealth.model_validate_json(output)
        if current.id != saved["id"] or current.image != saved["image"]:
            raise ValueError("PostgreSQL identity changed before health verification")
        if not current.running or current.paused or current.restarting:
            raise ValueError("PostgreSQL is not running normally")
        return current.health

    def start_postgres(self, run, receipt):
        # Start only the retained container. Ubuntu's Compose package does not
        # always implement `start --wait`; `up` could create a missing container.
        code, _ = run(["docker", "start", receipt["containers"]["postgres"]["id"]])
        if code:
            raise ValueError("PostgreSQL startup failed; preserve maintenance recovery")
        deadline = time.monotonic() + 180
        while (remaining := deadline - time.monotonic()) > 0:
            health = self.postgres_health(receipt, timeout=min(30, remaining))
            if health == "healthy":
                self.check_containers(receipt, postgres_only=True)
                return
            if health == "unhealthy":
                break
            time.sleep(min(2, max(0, deadline - time.monotonic())))
        raise ValueError(
            "PostgreSQL did not return healthy; preserve maintenance recovery"
        )

    def clear_owner(self, identity):
        if self.owner.exists() or self.owner.is_symlink():
            if (
                self.owner.is_symlink()
                or not self.owner.is_file()
                or self.owner.stat().st_size > 33
                or self.owner.read_text().strip() != identity
            ):
                raise ValueError("Maintenance owner changed; retain recovery evidence")
            self.owner.unlink()
            if os.name == "posix":
                descriptor = os.open(self.owner.parent, os.O_RDONLY)
                try:
                    os.fsync(descriptor)
                finally:
                    os.close(descriptor)

    def public_result(self, receipt, *, pending=False):
        result = {
            "exit_code": 0,
            "maintenance_pending": pending,
            "data": {
                "maintenance": {
                    key: receipt[key]
                    for key in (
                        "id",
                        "release",
                        "stage",
                        "reboot_confirmed",
                        "database_restart_confirmed",
                        "local_completed_at",
                        "updated",
                        "kind",
                        "package_count",
                        "package_stage",
                        "package_cleanup",
                        "window_skipped",
                    )
                }
            },
            "message": "Waiting for the host to return from reboot"
            if pending
            else "Local service recovery passed; independent public checks are required",
        }
        if receipt["window_skipped"]:
            result.update(
                exit_code=1,
                window_skipped=True,
                message="The scheduled start window closed before service interruption",
            )
        return result

    def update_packages(self, run, receipt, action):
        from .security_updates import PackageExecution

        code, output = run(
            [
                "/usr/bin/python3",
                str(Path(__file__).with_name("ubuntu_update.py").resolve()),
                action,
                "--state",
                str(self.adapter.state),
                "--id",
                receipt["id"],
                "--fingerprint",
                receipt["package_fingerprint"],
            ],
            stdout_only=True,
        )
        if code or len(output) > 4096:
            raise ValueError("Package maintenance requires a fresh recovery review")
        result = PackageExecution.model_validate(json.loads(output))
        if (
            result.id != receipt["id"]
            or result.fingerprint != receipt["package_fingerprint"]
        ):
            raise ValueError("Package maintenance receipt changed identity")
        if result.stage != ("prepared" if action == "prepare" else "installed"):
            raise ValueError("Package maintenance did not complete the expected stage")
        self.save(receipt, package_count=result.count, package_stage=result.stage)

    def finalize_packages(self, run, receipt):
        if receipt["kind"] != "security_updates":
            return
        try:
            code, output = run(
                [
                    "/usr/bin/python3",
                    str(Path(__file__).with_name("ubuntu_update.py").resolve()),
                    "finalize",
                    "--state",
                    str(self.adapter.state),
                    "--id",
                    receipt["id"],
                    "--fingerprint",
                    receipt["package_fingerprint"],
                ],
                stdout_only=True,
            )
            if (
                code
                or len(output) > 1024
                or json.loads(output)
                != {
                    "format": 1,
                    "id": receipt["id"],
                    "fingerprint": receipt["package_fingerprint"],
                    "retention": "applied",
                }
            ):
                raise ValueError("Package recovery storage cleanup is unavailable")
            status = "complete"
        except (ValueError, OSError):
            # Service recovery has already passed. Cleanup cannot turn it into
            # another package installation or reboot; report a separate retry.
            status = "unavailable"
        if receipt.get("package_cleanup") != status:
            self.save(receipt, package_cleanup=status)

    def within_window(self, window):
        return window is None or window["opens"] <= self.clock() < window["closes"]

    def skip_window(self, run, receipt):
        self.check_containers(receipt)
        if receipt["package_started"] or any(
            not row["running"] for row in self.containers().values()
        ):
            raise ValueError("Interrupted services require maintenance recovery")
        self.save(
            receipt,
            "ready",
            local_completed_at=self.clock(),
            failure=None,
            window_skipped=True,
        )
        self.finalize_packages(run, receipt)
        self.clear_owner(receipt["id"])
        return self.public_result(receipt)

    def execute(self, action, arguments, expected_revision):
        arguments = validate_arguments(
            arguments,
            updates=action == "apply_security_updates",
            allow_window=action != "resume_host_maintenance",
        )
        identity = arguments["maintenance_id"]
        resuming = action == "resume_host_maintenance"
        if action not in MAINTENANCE_ACTIONS or not self.enabled():
            raise ValueError("Ubuntu 24.04 maintenance prerequisites are not installed")
        info = self.system.info()
        with self.adapter.lock(maintenance_id=identity) as descriptor:
            env = dict(
                os.environ,
                VIDI_OPERATIONS_LOCK_FD=str(descriptor),
                VIDI_MAINTENANCE_ID=identity,
                VIDI_ROOT=str(self.adapter.root),
                LC_ALL="C",
                SYSTEMD_COLORS="0",
            )

            def run(command, **kwargs):
                return self.adapter.runner.run(
                    command, timeout=None, env=env, pass_fds=(descriptor,), **kwargs
                )

            receipt = self.read()
            if receipt and receipt["id"] == identity:
                if not resuming and receipt["fingerprint"] != digest(
                    [action, arguments, expected_revision]
                ):
                    raise ValueError(
                        "Maintenance identity belongs to a different request"
                    )
                if resuming and receipt["recovery_fingerprint"] != digest(
                    [action, arguments, expected_revision]
                ):
                    if expected_revision != self.adapter.revision():
                        raise ValueError(
                            "Host changed since the maintenance recovery review"
                        )
                    self.save(
                        receipt,
                        recovery_fingerprint=digest(
                            [action, arguments, expected_revision]
                        ),
                    )
                if receipt["stage"] == "ready":
                    self.finalize_packages(run, receipt)
                    self.clear_owner(identity)
                    return self.public_result(receipt)
            else:
                if resuming:
                    raise ValueError("No matching maintenance receipt to resume")
                if receipt and receipt["stage"] != "ready":
                    raise ValueError("Recover the existing host maintenance first")
                if expected_revision != self.adapter.revision():
                    raise ValueError("Host changed since maintenance confirmation")
                if not self.within_window(arguments.get("window")):
                    raise ValueError("The scheduled maintenance start window is closed")
                if receipt and receipt["kind"] == "security_updates":
                    self.finalize_packages(run, receipt)
                    if receipt["package_cleanup"] != "complete":
                        raise ValueError(
                            "Retry the existing package recovery cleanup before new maintenance"
                        )
                releases = read_releases(self.adapter.root)
                if releases["state"] != "idle" or not releases.get("current"):
                    raise ValueError(
                        "Reconcile the current release before host maintenance"
                    )
                if not re.fullmatch(r"[a-f0-9]{64}", releases["current"]["identity"]):
                    raise ValueError(
                        "A verified release bundle is required for host maintenance"
                    )
                now = self.clock()
                receipt = {
                    "id": identity,
                    "fingerprint": digest([action, arguments, expected_revision]),
                    "release": releases["current"]["release"],
                    "bundle": releases["current"]["identity"],
                    "boot_before": info["boot_id"],
                    "created": now,
                    "updated": now,
                    "stage": "preparing",
                    "containers": self.containers(),
                    "kind": "security_updates"
                    if action == "apply_security_updates"
                    else "database_restart"
                    if action == "restart_database"
                    else "reboot",
                    "package_fingerprint": arguments.get("package_fingerprint"),
                    "window": arguments.get("window"),
                }
                self.save(receipt)
                receipt = self.read()
            atomic_write(self.owner, (identity + "\n").encode())
            try:
                # Check again under the shared lock. A native service already
                # active when coordination was installed must finish first.
                if self.update_coordination() != "ready":
                    raise ValueError(
                        "Wait for Ubuntu update coordination before maintenance"
                    )
                if receipt["stage"] != "awaiting_reboot":
                    self.check_shutdown(run)
                if resuming and receipt["stage"] in {
                    "preparing",
                    "backup",
                    "draining",
                    "updating",
                }:
                    # Recovery restores services without repeating a partially
                    # admitted interruption. A new reboot needs a new review.
                    self.save(receipt, "recovery_required")
                if receipt["stage"] in {"preparing", "backup"}:
                    if not self.within_window(receipt["window"]):
                        return self.skip_window(run, receipt)
                    code, output = run(
                        [
                            "systemctl",
                            "is-enabled",
                            "docker.service",
                            "vidi-operations-executor.service",
                        ]
                    )
                    if code or output.splitlines() != ["enabled", "enabled"]:
                        raise ValueError(
                            "Docker and the Operations executor must be enabled at boot"
                        )
                    if self.postgres_health(receipt) != "healthy":
                        raise ValueError(
                            "PostgreSQL must be healthy before host interruption"
                        )
                    code, _ = run(
                        [
                            "python3",
                            "deploy/production/release-bundle.py",
                            "verify-runtime",
                            "--root",
                            str(self.adapter.root),
                            "--release",
                            receipt["release"],
                            "--expected-bundle",
                            receipt["bundle"],
                        ]
                    )
                    if code:
                        raise ValueError(
                            "Saved runtime bundle could not be verified; host interruption was blocked"
                        )
                    if receipt["kind"] == "security_updates":
                        self.update_packages(run, receipt, "prepare")
                    if receipt["kind"] == "database_restart":
                        self.save(
                            receipt, database_started_before=self.database_process()
                        )
                    self.save(receipt, "backup")
                    self.save(receipt, backup=self.fresh_backup(run, receipt))
                    if not self.within_window(receipt["window"]):
                        return self.skip_window(run, receipt)
                    self.save(receipt, "draining")
                if receipt["stage"] == "draining":
                    self.check_containers(receipt)
                    if not self.within_window(receipt["window"]) and all(
                        row["running"] for row in self.containers().values()
                    ):
                        if receipt["drain_started"]:
                            raise ValueError(
                                "Expired maintenance with uncertain shutdown intent requires recovery review"
                            )
                        return self.skip_window(run, receipt)
                    if not receipt["drain_started"]:
                        self.save(receipt, drain_started=True)
                    # Stop every writer (including Relay) before PostgreSQL.
                    # Docker preserves the explicit stopped state across
                    # daemon/host restarts.
                    self.stop_writers(run)
                    self.check_containers(receipt, writers_only=True, stopped=True)
                    self.stop_postgres(run)
                    self.check_containers(receipt, stopped=True)
                    if receipt["kind"] == "security_updates":
                        self.save(receipt, "updating", package_started=True)
                    elif receipt["kind"] == "database_restart":
                        # Persist the stop boundary before starting PostgreSQL. A
                        # restarted executor can repeat startup, never the stop.
                        self.save(receipt, "restoring")
                if receipt["stage"] == "updating":
                    self.check_containers(receipt, stopped=True)
                    self.update_packages(run, receipt, "install")
                    self.check_containers(receipt, stopped=True)
                if receipt["stage"] in {"draining", "updating"}:
                    self.save(
                        receipt, "awaiting_reboot", reboot_requested_at=self.clock()
                    )
                    # Persist intent first. A restarted executor never repeats
                    # this command just because its acknowledgement was lost.
                    code, _ = run(["systemctl", "reboot", "--no-block"])
                    if code:
                        raise ValueError(
                            "Reboot request was not confirmed; resume maintenance recovery"
                        )
                    return self.public_result(receipt, pending=True)
                if receipt["stage"] == "awaiting_reboot":
                    if info["boot_id"] == receipt["boot_before"]:
                        if (
                            0
                            <= self.clock() - receipt["reboot_requested_at"]
                            <= REBOOT_WAIT
                        ):
                            return self.public_result(receipt, pending=True)
                        raise ValueError(
                            "Reboot was not observed; review maintenance recovery"
                        )
                    self.check_containers(receipt, stopped=True)
                    self.save(
                        receipt,
                        "restoring",
                        boot_after=info["boot_id"],
                        reboot_confirmed=True,
                    )
                if receipt["stage"] == "recovery_required":
                    if not resuming:
                        raise ValueError(
                            "Review and resume interrupted host maintenance"
                        )
                    self.check_containers(receipt, postgres_only=True)
                    if (
                        receipt["kind"] == "security_updates"
                        and receipt["package_started"]
                    ):
                        releases = read_releases(self.adapter.root)
                        if (
                            self.adapter.release() != receipt["release"]
                            or releases.get("current", {}).get("identity")
                            != receipt["bundle"]
                            or releases["state"]
                            in {"unavailable", "inconsistent", "running"}
                            or (
                                releases.get("latest", {}).get("status")
                                in {"activating", "deploying", "interrupted"}
                                and releases["latest"].get("bundle")
                                != receipt["bundle"]
                            )
                        ):
                            raise ValueError("Release changed before package recovery")
                        # A failed service recovery may have restarted writers.
                        # Drain them (including Relay) before finishing the
                        # reviewed package plan.
                        self.stop_writers(run)
                        self.check_containers(receipt, writers_only=True, stopped=True)
                        self.stop_postgres(
                            run,
                            message="Service shutdown failed before package recovery",
                        )
                        self.check_containers(receipt, stopped=True)
                        self.update_packages(run, receipt, "recover")
                    self.save(
                        receipt,
                        "restoring",
                        boot_after=info["boot_id"],
                        reboot_confirmed=info["boot_id"] != receipt["boot_before"],
                    )
                if receipt["stage"] == "restoring":
                    self.check_containers(receipt, postgres_only=True)
                    if self.adapter.release() != receipt["release"]:
                        raise ValueError(
                            "Active release changed during maintenance recovery"
                        )
                    releases = read_releases(self.adapter.root)
                    if (
                        releases.get("current", {}).get("identity") != receipt["bundle"]
                        or releases["state"]
                        in {"unavailable", "inconsistent", "running"}
                        or (
                            releases.get("latest", {}).get("status")
                            in {"activating", "deploying", "interrupted"}
                            and releases["latest"].get("bundle") != receipt["bundle"]
                        )
                    ):
                        raise ValueError(
                            "Release bundle changed during maintenance recovery"
                        )
                    self.start_postgres(run, receipt)
                    if receipt["kind"] == "database_restart":
                        started = self.database_process()
                        confirmed = (
                            receipt["database_started_before"] is not None
                            and started != receipt["database_started_before"]
                        )
                        if not confirmed and not resuming:
                            raise ValueError("A new database process was not confirmed")
                        self.save(receipt, database_restart_confirmed=confirmed)
                    code, _ = run(
                        [
                            "python3",
                            "deploy/production/release-bundle.py",
                            "reconcile",
                            "--root",
                            str(self.adapter.root),
                        ]
                    )
                    if code:
                        raise ValueError(
                            "Ordered release recovery failed; preserve maintenance recovery"
                        )
                    self.save(
                        receipt, "ready", local_completed_at=self.clock(), failure=None
                    )
                    self.finalize_packages(run, receipt)
                    self.clear_owner(identity)
                    return self.public_result(receipt)
                raise ValueError("Unsupported maintenance recovery stage")
            except (ValueError, OSError) as error:
                self.save(
                    receipt,
                    "recovery_required",
                    failure="Host maintenance needs a fresh recovery review",
                )
                raise ValueError(
                    "Host maintenance requires recovery; inspect its durable receipt"
                ) from error

    def check_shutdown(self, run):
        code, output = run(
            [
                "systemctl",
                "list-jobs",
                "--no-legend",
                "--no-pager",
                "--plain",
                "--full",
                "reboot.target",
                "shutdown.target",
                "poweroff.target",
                "halt.target",
                "kexec.target",
            ]
        )
        if code or output.strip():
            raise ValueError(
                "A shutdown is pending or unavailable; maintenance is blocked"
            )
