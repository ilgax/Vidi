import uuid
from datetime import datetime

from pydantic import BaseModel, ConfigDict


class AlertRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    device_id: uuid.UUID
    type: str
    score: int
    triggered_at: datetime
    resolved_at: datetime | None
    acknowledged: bool


class AlertUpdate(BaseModel):
    acknowledged: bool | None = None
    resolved_at: datetime | None = None