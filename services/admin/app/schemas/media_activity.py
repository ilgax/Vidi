import uuid
from datetime import datetime

from pydantic import BaseModel, ConfigDict


class MediaActivityRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    client_activity_id: uuid.UUID
    device_id: uuid.UUID
    package_name: str
    app_name: str
    title: str | None
    creator: str | None
    subtitle: str | None
    artwork_sha256: str | None = None
    app_icon_sha256: str | None = None
    category: str | None = None
    category_confidence: int | None = None
    media_duration_ms: int | None
    first_started_at: datetime
    last_ended_at: datetime
    observed_playing_ms: int
    # Union of this activity's intervals clipped to the selected range. The
    # timeline duration must come from observed PLAYING intervals, never from
    # first_started_at -> last_ended_at.
    playing_ms: int = 0


class MediaAppTotal(BaseModel):
    icon_device_id: uuid.UUID | None = None
    app_icon_sha256: str | None = None
    package_name: str
    app_name: str
    playing_ms: int


class MediaActivitySummary(BaseModel):
    total_playing_ms: int
    apps: list[MediaAppTotal]


class MediaActivityPage(BaseModel):
    items: list[MediaActivityRead]
    next_cursor: str | None
    summary: MediaActivitySummary