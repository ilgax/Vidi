import uuid
from datetime import datetime

from typing import Optional

from pydantic import BaseModel, ConfigDict


# Posted by the CoreDNS plugin
class DNSLogCreate(BaseModel):
    device_id: uuid.UUID
    domain: str
    blocked: bool = False
    ip: Optional[str] = None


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


class DomainStat(BaseModel):
    domain: str
    count: int
    blocked_count: int


class DNSStats(BaseModel):
    total: int
    blocked: int
    top_domains: list[DomainStat]