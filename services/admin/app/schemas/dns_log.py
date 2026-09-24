import uuid
from datetime import datetime
from typing import Literal

from pydantic import BaseModel, ConfigDict

KNOWN_BLOCK_CATEGORIES = frozenset(
    {
        "abuse",
        "ads",
        "crypto",
        "drugs",
        "facebook",
        "fraud",
        "gambling",
        "malware",
        "phishing",
        "piracy",
        "porn",
        "ransomware",
        "redirect",
        "scam",
        "tiktok",
        "torrent",
        "tracking",
        "twitter",
    }
)


# Posted by the CoreDNS plugin


class DNSLogRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: int
    device_id: uuid.UUID
    domain: str
    queried_at: datetime
    blocked: bool
    block_reason: str | None = None
    block_categories: list[str] | None = None


class DNSLogPage(BaseModel):
    items: list[DNSLogRead]
    # None means this is the last page (fewer results than limit were returned)
    next_cursor: int | None


class DomainStat(BaseModel):
    domain: str
    count: int
    blocked_count: int


class DNSActivityBucket(BaseModel):
    start: datetime
    total: int
    allowed: int
    blocked: int


class DNSBlockBreakdown(BaseModel):
    kind: Literal["category", "manual", "other"]
    category_id: str | None
    count: int


class DNSChart(BaseModel):
    window: Literal["today", "7d", "30d"]
    timezone: str
    range_start: datetime
    range_end: datetime
    generated_at: datetime
    granularity: Literal["hour", "day"]
    through_log_id: int | None
    activity: list[DNSActivityBucket]
    breakdown: list[DNSBlockBreakdown]


class DNSStats(BaseModel):
    total: int
    blocked: int
    top_domains: list[DomainStat]
    chart: DNSChart | None = None
