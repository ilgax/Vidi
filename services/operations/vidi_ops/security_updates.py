"""Positive package metadata from the isolated Ubuntu system-Python helper."""

from pathlib import Path
from typing import Annotated, Literal

from pydantic import BaseModel, ConfigDict, Field, TypeAdapter, model_validator


class Record(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)


class Package(Record):
    name: str = Field(max_length=160, pattern=r"^[a-z0-9][a-z0-9+.-]*(?::[a-z0-9-]+)?$")
    installed: str | None = Field(pattern=r"^[A-Za-z0-9.+:~_-]{1,160}$")
    candidate: str = Field(pattern=r"^[A-Za-z0-9.+:~_-]{1,160}$")
    sha256: str = Field(pattern=r"^[a-f0-9]{64}$")
    security: bool


class PackageExecution(Record):
    format: Literal[1]
    id: str = Field(pattern=r"^[a-f0-9]{32}$")
    fingerprint: str = Field(pattern=r"^[a-f0-9]{64}$")
    stage: Literal["prepared", "installing", "installed", "recovery_required"]
    count: int = Field(ge=1, le=300)
    updated: float
    reboot_required: bool


class Available(Record):
    format: Literal[1]
    available: Literal[True]
    observed_at: float
    distribution: Literal["Ubuntu 24.04"]
    packages: list[Package] = Field(max_length=300)
    count: int = Field(ge=0, le=300)
    held_count: int = Field(ge=0, le=100000)
    fingerprint: str = Field(pattern=r"^[a-f0-9]{64}$")
    reboot_required: bool
    index_freshness: Literal["fresh", "unverified"]
    index_refreshed_at: float | None = None

    @model_validator(mode="after")
    def consistency(self):
        if (
            self.count != len(self.packages)
            or len({p.name for p in self.packages}) != self.count
        ):
            raise ValueError("Inconsistent package inventory")
        if self.index_freshness == "fresh" and (
            self.index_refreshed_at is None
            or not 0 <= self.observed_at - self.index_refreshed_at <= 21600
        ):
            raise ValueError("Fresh package indexes require matching refresh evidence")
        return self


class Unavailable(Record):
    format: Literal[1]
    available: Literal[False]
    observed_at: float
    reason: Literal["Ubuntu security package inspection is unavailable"]


Report = TypeAdapter(
    Annotated[Available | Unavailable, Field(discriminator="available")]
)


def execute(adapter, *, refresh=False):
    command = [
        "/usr/bin/python3",
        str(Path(__file__).with_name("ubuntu_packages.py").resolve()),
        "refresh" if refresh else "inspect",
        "--state",
        str(adapter.state / "security-index.json"),
    ]

    def read():
        code, output = adapter.runner.run(
            command, timeout=None if refresh else 60, stdout_only=True
        )
        try:
            if len(output.encode()) > 60000:
                raise ValueError("Package report exceeds the output bound")
            data = Report.validate_json(output).model_dump()
        except ValueError as error:
            raise ValueError(
                "Ubuntu security package inspection is unavailable"
            ) from error
        if code != 0 or not data["available"]:
            return {
                "exit_code": 1,
                "message": "Ubuntu security package inspection is unavailable",
            }
        return {"exit_code": 0, "data": data}

    if refresh:
        with adapter.lock():
            return read()
    return read()


def clean_result(result):
    # Only validated public package metadata can bypass generic text redaction.
    # Valid package names can contain "secret" or "password"; repository URLs,
    # arbitrary output and private APT configuration are never accepted here.
    data = Report.validate_python(result.get("data")).model_dump()
    if result.get("exit_code", 0) != 0 or not data["available"]:
        raise ValueError("Successful package inspection requires positive evidence")
    return {"exit_code": 0, "data": data}
