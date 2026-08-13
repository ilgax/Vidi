import uuid
from datetime import datetime
from typing import Literal

from pydantic import BaseModel, ConfigDict


class DeviceRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: str
    student_id: uuid.UUID
    udid: str
    platform: str
    name: str | None
    model: str | None
    os_version: str | None
    last_checkin: datetime | None
    last_private_relay_attempt_at: datetime | None
    last_ip: str | None
    last_asn: str | None
    last_ip_type: str | None
    grace_period_mins: int
    removed_at: datetime | None
    enrollment_status: Literal["enrolled", "removed"]
    locked_until: datetime | None
    enrolled_at: datetime


class DeviceUpdate(BaseModel):
    name: str | None = None
    grace_period_mins: int | None = None


class DeviceLockRequest(BaseModel):
    duration_mins: int | None = None  # NULL = indefinite
    message: str | None = None
    image_url: str | None = None


class CheckinRequest(BaseModel):
    # Optional fields to update on each heartbeat
    os_version: str | None = None
    model: str | None = None
    name: str | None = None


class CheckinResponse(BaseModel):
    status: str
    # Future: commands for the device
    commands: list[dict] = []
