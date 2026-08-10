import uuid
from datetime import datetime
from typing import Any, Literal

from pydantic import BaseModel, ConfigDict, Field

RuleType = Literal[
    "always_block",
    "temporary_block",
    "daily_allowance",
    "weekly_allowance",
    "curfew",
]
RuleMode = Literal["inherit", "disabled", "configured"]


class AppBlockRuleCreate(BaseModel):
    package_name: str = Field(min_length=1, max_length=255)
    rule_type: RuleType
    mode: RuleMode
    config: dict[str, Any] | None = None
    app_label: str | None = Field(default=None, max_length=200)
    student_id: uuid.UUID | None = None
    device_id: uuid.UUID | None = None


class AppBlockRuleRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    package_name: str
    rule_type: RuleType
    mode: RuleMode
    config: dict[str, Any] | None
    app_label: str | None
    created_by: uuid.UUID
    student_id: uuid.UUID | None
    device_id: uuid.UUID | None
    created_at: datetime
    updated_at: datetime


class AppBlockAttemptRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    client_event_id: uuid.UUID
    device_id: uuid.UUID
    package_name: str
    app_label: str | None
    reason: str
    attempted_at: datetime
