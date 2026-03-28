import uuid
from datetime import datetime

from pydantic import BaseModel, ConfigDict


# Posted by the CoreDNS plugin
class DNSLogCreate(BaseModel):
    device_id: uuid.UUID
    domain: str
    blocked: bool = False


class DNSLogRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: int
    device_id: uuid.UUID
    domain: str
    queried_at: datetime
    blocked: bool


class DNSLogPage(BaseModel):
    items: list[DNSLogRead]
    # None means this is the last page (fewer results than limit were returned)
    next_cursor: int | None