import uuid
from datetime import datetime
from typing import Literal

from pydantic import BaseModel, ConfigDict


class BrowsingActivityRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: int
    device_id: uuid.UUID
    site: str
    classification: Literal["browsing"]
    confidence: int
    foreground_package: str
    started_at: datetime
    last_observed_at: datetime
    dns_query_count: int


class BrowsingActivityPage(BaseModel):
    items: list[BrowsingActivityRead]
    next_cursor: int | None
