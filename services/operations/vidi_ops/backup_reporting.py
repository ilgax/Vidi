"""Read verifier receipts without exposing restored data or recovery credentials."""

from pathlib import Path
from typing import Annotated, Literal

from pydantic import BaseModel, ConfigDict, Field, field_validator, model_validator

from .contracts import SNAPSHOT_KEY

Metadata = Annotated[str, Field(pattern=r"^[A-Za-z0-9_.:+-]{1,100}$")]


class Record(BaseModel):
    model_config = ConfigDict(extra="forbid", strict=True, allow_inf_nan=False)


class Schema(Record):
    alembic: Metadata | None = None
    nanomdm: Metadata | None = None


class Report(Record):
    snapshot_key: str = Field(max_length=300)
    snapshot_created_at: Metadata | None
    release: Metadata | None
    schema_metadata: Schema = Field(alias="schema")
    database_checks: Literal["passed"]

    @field_validator("snapshot_key")
    @classmethod
    def check_snapshot(cls, value):
        if not SNAPSHOT_KEY.fullmatch(value):
            raise ValueError("Invalid snapshot identity")
        return value


class Receipt(Record):
    status: Literal["running", "succeeded", "failed"]
    stage: Literal[
        "initializing",
        "pull",
        "materialize",
        "start_database",
        "validate_database",
        "cleanup",
        "complete",
    ]
    started_at: int = Field(ge=0)
    completed_at: int | None = Field(ge=0)
    exit_code: int = Field(ge=0, le=255)
    report: Report | None

    @model_validator(mode="after")
    def check_outcome(self):
        if self.completed_at is not None and self.completed_at < self.started_at:
            raise ValueError("Receipt clock moved backwards")
        if self.status == "running" and self.completed_at is not None:
            raise ValueError("Running verification cannot be completed")
        if self.status != "running" and self.completed_at is None:
            raise ValueError("Completed verification needs a timestamp")
        if self.status == "succeeded" and (
            self.report is None or self.exit_code != 0 or self.stage != "complete"
        ):
            raise ValueError("Successful verification needs evidence")
        return self


class Verification(Record):
    available: bool
    latest: Receipt | None = None
    last_success: Receipt | None = None


def read_verification(root: Path) -> dict:
    try:
        records = {}
        for name, filename in (
            ("latest", "latest.json"),
            ("last_success", "last-success.json"),
        ):
            path = root / filename
            if not path.exists():
                records[name] = None
                continue
            with path.open("rb") as handle:
                data = handle.read(16385)
            if len(data) > 16384:
                raise ValueError("Receipt exceeds its size limit")
            record = Receipt.model_validate_json(data)
            if name == "last_success" and record.status != "succeeded":
                raise ValueError("Last successful receipt is invalid")
            records[name] = record.model_dump(by_alias=True)
        return {"available": records["latest"] is not None, **records}
    except (OSError, ValueError):
        return {"available": False, "latest": None, "last_success": None}
