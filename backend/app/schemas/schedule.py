import uuid
from datetime import time

from pydantic import BaseModel, ConfigDict, field_validator


class ScheduleCreate(BaseModel):
    student_id: uuid.UUID
    days_of_week: list[int]
    start_time: time
    end_time: time
    timezone: str

    @field_validator("days_of_week")
    @classmethod
    def validate_days(cls, v: list[int]) -> list[int]:
        if not v:
            raise ValueError("days_of_week must not be empty")
        if any(d < 0 or d > 6 for d in v):
            raise ValueError("days_of_week values must be 0 (Sun) through 6 (Sat)")
        return v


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