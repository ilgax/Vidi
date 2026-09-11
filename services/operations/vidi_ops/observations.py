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
    Service: Literal["admin", "core", "dns", "mdm", "proxy", "postgres"]
    State: str | None = Field(max_length=30, default=None)
    Health: str | None = Field(max_length=30, default=None)
    ExitCode: int | None = None


class Timer(ObservationRecord):
    name: str = Field(max_length=100, pattern=r"^vidi-[a-z-]+\.timer$")
    available: bool
    status: str = Field(max_length=2000, default="")


class HostObservation(ObservationRecord):
    executor_version: str = Field(max_length=80)
    observed_at: float
    release: str | None = Field(default=None, pattern=r"^v[0-9]+\.[0-9]+\.[0-9]+$")
    recovery_required: bool = False
    disk: Disk
    memory: Memory | None = None
    inodes: Inodes | None = None
    load: list[Annotated[float, Field(ge=0)]] | None = Field(
        min_length=3, max_length=3, default=None
    )
    services: list[Service] = Field(max_length=6, default_factory=list)
    timers: list[Timer] = Field(max_length=8, default_factory=list)
    service_probe: Literal["ok", "unavailable"] | None = None
    backup_verification: Verification | None = None
    releases: Releases | None = None

    @model_validator(mode="after")
    def unique_resources(self):
        if len({item.Service for item in self.services}) != len(self.services) or len(
            {item.name for item in self.timers}
        ) != len(self.timers):
            raise ValueError("Duplicate observed resource")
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
    return cleaned
