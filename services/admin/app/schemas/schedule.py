import uuid
from datetime import time
from zoneinfo import ZoneInfo, ZoneInfoNotFoundError

from pydantic import BaseModel, ConfigDict, field_validator


def validate_timezone(value: str | None) -> str | None:
    if value is None:
        return None
    normalized = value.strip()
    if not normalized:
        raise ValueError("timezone must not be blank")
    try:
        ZoneInfo(normalized)
    except ZoneInfoNotFoundError as exc:
        raise ValueError(
            f"timezone is not a valid IANA timezone: {normalized}"
        ) from exc
    return normalized


class ScheduleCreate(BaseModel):
    student_id: uuid.UUID
    days_of_week: list[int]
    start_time: time
    end_time: time
    timezone: str | None = None

    @field_validator("days_of_week")
    @classmethod
    def validate_days(cls, v: list[int]) -> list[int]:
        if not v:
            raise ValueError("days_of_week must not be empty")
        if any(d < 0 or d > 6 for d in v):
            raise ValueError("days_of_week values must be 0 (Sun) through 6 (Sat)")
        return v

    @field_validator("timezone")
    @classmethod
    def validate_timezone(cls, v: str | None) -> str | None:
        return validate_timezone(v)


class ScheduleRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    student_id: uuid.UUID
    days_of_week: list[int]
    start_time: time
    end_time: time
    timezone: str


class ScheduleUpdate(BaseModel):
    days_of_week: list[int] | None = None
    start_time: time | None = None
    end_time: time | None = None
    timezone: str | None = None

    @field_validator("days_of_week")
    @classmethod
    def validate_days(cls, v: list[int] | None) -> list[int] | None:
        if v is None:
            return v
        if not v:
            raise ValueError("days_of_week must not be empty")
        if any(d < 0 or d > 6 for d in v):
            raise ValueError("days_of_week values must be 0 (Sun) through 6 (Sat)")
        return v

    @field_validator("timezone")
    @classmethod
    def validate_timezone(cls, v: str | None) -> str | None:
        return validate_timezone(v)
