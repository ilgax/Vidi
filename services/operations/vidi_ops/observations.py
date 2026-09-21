"""A positive schema prevents arbitrary executor payloads becoming dashboard data."""

from typing import Annotated, Literal

from pydantic import BaseModel, ConfigDict, Field, model_validator

from .backup_reporting import Verification
from .contracts import sanitize
from .release_reporting import Releases


class ObservationRecord(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)


class Disk(ObservationRecord):
    total: int = Field(ge=0)
    free: int = Field(ge=0)
    used: int = Field(ge=0)

    @model_validator(mode="after")
    def capacity(self):
        if self.free + self.used > self.total:
            raise ValueError("Invalid disk capacity")
        return self


class Memory(ObservationRecord):
    MemTotal: int = Field(ge=0)
    MemAvailable: int = Field(ge=0)
    SwapTotal: int = Field(ge=0)
    SwapFree: int = Field(ge=0)

    @model_validator(mode="after")
    def capacity(self):
        if self.MemAvailable > self.MemTotal or self.SwapFree > self.SwapTotal:
            raise ValueError("Invalid memory capacity")
        return self


class Inodes(ObservationRecord):
    total: int = Field(ge=0)
    free: int = Field(ge=0)

    @model_validator(mode="after")
    def capacity(self):
        if self.free > self.total:
            raise ValueError("Invalid inode capacity")
        return self


class Service(ObservationRecord):
    Service: Literal["admin", "core", "dns", "mdm", "proxy", "postgres", "relay"]
    State: str | None = Field(max_length=30, default=None)
    Health: str | None = Field(max_length=30, default=None)
    ExitCode: int | None = None


class Timer(ObservationRecord):
    name: str = Field(max_length=100, pattern=r"^vidi-[a-z-]+\.timer$")
    available: bool
    status: str = Field(max_length=2000, default="")
    revision: str | None = Field(default=None, pattern=r"^[a-f0-9]{64}$")
    repairable: bool = False
    repair_issue: (
        Literal[
            "overrides",
            "unsupported_file",
            "unmanaged_definition",
            "service_busy",
            "unavailable",
        ]
        | None
    ) = None
    definitions_match: bool | None = None
    ready: bool | None = None
    active: str | None = Field(default=None, max_length=30)
    enabled: str | None = Field(default=None, max_length=30)
    service_state: str | None = Field(default=None, max_length=30)
    service_result: str | None = Field(default=None, max_length=30)
    service_exit: str | None = Field(default=None, pattern=r"^[0-9]{1,3}$")


class CPU(ObservationRecord):
    cores: int = Field(ge=1, le=65536)
    interval_seconds: float = Field(gt=0, le=120)
    busy_percent: float = Field(ge=0, le=100)
    iowait_percent: float = Field(ge=0, le=100)
    steal_percent: float = Field(ge=0, le=100)

    @model_validator(mode="after")
    def accounting(self):
        if self.busy_percent + self.iowait_percent + self.steal_percent > 100.000001:
            raise ValueError("Invalid CPU accounting")
        return self


class ContainerResources(ObservationRecord):
    service: Literal["admin", "core", "dns", "mdm", "proxy", "postgres", "relay"]
    container_id: str = Field(pattern=r"^[a-f0-9]{64}$")
    restart_count: int = Field(ge=0)
    oom_killed: bool
    memory_limit_bytes: int = Field(ge=0)
    memory_reservation_bytes: int = Field(ge=0)
    # Docker: -1 means unlimited swap, 0 means unset; positive is memory + swap.
    memory_swap_limit_bytes: int = Field(ge=-1)
    nano_cpus: int = Field(ge=0)
    cpu_period: int = Field(ge=0)
    cpu_quota: int = Field(ge=-1)
    cpu_shares: int = Field(ge=0)
    cpuset: str = Field(max_length=4096, pattern=r"^(?:[0-9,-]+)?$")
    pids_limit: int | None = Field(default=None, ge=-1)


class DockerDiskRow(ObservationRecord):
    category: Literal["Images", "Containers", "Local Volumes", "Build Cache"]
    total: int = Field(ge=0)
    active: int = Field(ge=0)
    # Preserve Docker's rounded display values; they are not exact byte counts.
    size: str = Field(max_length=40, pattern=r"^[0-9]+(?:\.[0-9]+)?[kMGTPE]?B$")
    reclaimable: str = Field(
        max_length=55,
        pattern=r"^[0-9]+(?:\.[0-9]+)?[kMGTPE]?B(?: \([0-9]+%\))?$",
    )

    @model_validator(mode="after")
    def count(self):
        if self.active > self.total:
            raise ValueError("Invalid Docker object count")
        return self


class DockerDisk(ObservationRecord):
    observed_at: float
    rows: list[DockerDiskRow] = Field(min_length=4, max_length=4)

    @model_validator(mode="after")
    def unique_categories(self):
        if len({row.category for row in self.rows}) != 4:
            raise ValueError("Duplicate Docker storage category")
        return self


class MaintenanceCurrent(ObservationRecord):
    id: str = Field(pattern=r"^[a-f0-9]{32}$")
    release: str = Field(pattern=r"^v[0-9]+\.[0-9]+\.[0-9]+$")
    created: float
    updated: float
    kind: Literal["reboot", "security_updates", "database_restart"] = "reboot"
    database_restart_confirmed: bool = False
    package_count: int | None = Field(default=None, ge=1, le=300)
    package_cleanup: Literal["complete", "unavailable"] | None = None
    window_skipped: bool = False
    package_stage: (
        Literal["prepared", "installing", "installed", "recovery_required"] | None
    ) = None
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
    reboot_requested_at: float | None = None
    local_completed_at: float | None = None
    reboot_confirmed: bool
    failure: Literal["Host maintenance needs a fresh recovery review"] | None = None
    backup_snapshot: str | None = Field(default=None, max_length=300)


class HostMaintenance(ObservationRecord):
    supported: bool
    os: Literal["Ubuntu 24.04", "unsupported", "unavailable"]
    boot_id: str | None = Field(
        default=None, pattern=r"^[a-f0-9]{8}(?:-[a-f0-9]{4}){3}-[a-f0-9]{12}$"
    )
    reboot_required: bool | None
    update_coordination: Literal["ready", "busy", "unavailable"] = "unavailable"
    scheduling_supported: bool = False
    current: MaintenanceCurrent | None = None
    receipt_unavailable: bool = False


class OperationsRelease(ObservationRecord):
    release: str = Field(max_length=80, pattern=r"^v[0-9]+\.[0-9]+\.[0-9]+$")
    commit: str = Field(pattern=r"^[a-f0-9]{40}$")


class HostObservation(ObservationRecord):
    operations_release: OperationsRelease | None = None
    executor_version: str = Field(max_length=80)
    observed_at: float
    release: str | None = Field(default=None, pattern=r"^v[0-9]+\.[0-9]+\.[0-9]+$")
    recovery_required: bool = False
    disk: Disk
    memory: Memory | None = None
    inodes: Inodes | None = None
    cpu: CPU | None = None
    docker_disk: DockerDisk | None = None
    container_resources: list[ContainerResources] = Field(
        max_length=7, default_factory=list
    )
    load: list[Annotated[float, Field(ge=0)]] | None = Field(
        min_length=3, max_length=3, default=None
    )
    services: list[Service] = Field(max_length=7, default_factory=list)
    timers: list[Timer] = Field(max_length=8, default_factory=list)
    service_probe: Literal["ok", "unavailable"] | None = None
    backup_verification: Verification | None = None
    releases: Releases | None = None
    host_maintenance: HostMaintenance | None = None

    @model_validator(mode="after")
    def unique_resources(self):
        if len({item.Service for item in self.services}) != len(self.services) or len(
            {item.name for item in self.timers}
        ) != len(self.timers):
            raise ValueError("Duplicate observed resource")
        if len({item.service for item in self.container_resources}) != len(
            self.container_resources
        ) or len({item.container_id for item in self.container_resources}) != len(
            self.container_resources
        ):
            raise ValueError("Duplicate container resource")
        return self


def clean_observation(data):
    parsed = HostObservation.model_validate(data)
    cleaned = sanitize(parsed.model_dump(exclude_none=True, by_alias=True))
    if parsed.releases:
        # This schema contains only validated public identities and fixed enums.
        # Preserve bootstrap digests that generic opaque-string redaction masks.
        cleaned["releases"] = parsed.releases.model_dump(
            exclude_none=True, by_alias=True
        )
    # The positive schema permits only service identities and resource metadata.
    # Keep validated container IDs so replacement is not mistaken for a reset
    # in the restart count of the same container.
    cleaned["container_resources"] = [
        item.model_dump(exclude_none=True) for item in parsed.container_resources
    ]
    return cleaned
