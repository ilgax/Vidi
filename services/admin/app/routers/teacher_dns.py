import uuid
from datetime import datetime
from typing import Annotated

from fastapi import APIRouter, Depends, Query, Request
from sqlalchemy import func, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.dns_log import DNSLogPage, DNSLogRead, DNSStats, DomainStat

router = APIRouter(prefix="/api/teacher", tags=["teacher-dns"])


@router.get("/dns-logs", response_model=DataResponse[DNSLogPage])
@limiter.limit("100/minute")
async def list_dns_logs(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: Annotated[uuid.UUID | None, Query()] = None,
    student_id: Annotated[uuid.UUID | None, Query()] = None,
    domain: Annotated[str | None, Query()] = None,
    since: Annotated[datetime | None, Query()] = None,
    until: Annotated[datetime | None, Query()] = None,
    limit: Annotated[int, Query(ge=1, le=500)] = 100,
    before: Annotated[int | None, Query()] = None,
) -> DataResponse[DNSLogPage]:
    query = (
        select(DnsLog)
        .join(Device, Device.id == DnsLog.device_id)
        .join(User, User.id == Device.student_id)
        .order_by(DnsLog.id.desc())
    )

    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)

    if before is not None:
        query = query.where(DnsLog.id < before)
    if device_id is not None:
        query = query.where(DnsLog.device_id == device_id)
    if student_id is not None:
        query = query.where(User.id == student_id)
    if domain is not None:
        escaped = domain.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")
        query = query.where(DnsLog.domain.ilike(f"%{escaped}%", escape="\\"))
    if since is not None:
        query = query.where(DnsLog.queried_at >= since)
    if until is not None:
        query = query.where(DnsLog.queried_at <= until)

    query = query.limit(limit)
    result = await session.execute(query)
    logs = result.scalars().all()

    next_cursor = logs[-1].id if len(logs) == limit else None
    return DataResponse(
        data=DNSLogPage(
            items=[DNSLogRead.model_validate(item) for item in logs],
            next_cursor=next_cursor,
        )
    )


@router.get("/dns-stats", response_model=DataResponse[DNSStats])
@limiter.limit("100/minute")
async def get_dns_stats(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: Annotated[uuid.UUID | None, Query()] = None,
    student_id: Annotated[uuid.UUID | None, Query()] = None,
    since: Annotated[datetime | None, Query()] = None,
    until: Annotated[datetime | None, Query()] = None,
    top_n: Annotated[int, Query(ge=1, le=50)] = 10,
) -> DataResponse[DNSStats]:
    def _apply_filters(q):
        q = q.join(Device, Device.id == DnsLog.device_id).join(
            User, User.id == Device.student_id
        )
        if teacher.role != "dev":
            q = q.where(User.created_by == teacher.id)
        if device_id is not None:
            q = q.where(DnsLog.device_id == device_id)
        if student_id is not None:
            q = q.where(User.id == student_id)
        if since is not None:
            q = q.where(DnsLog.queried_at >= since)
        if until is not None:
            q = q.where(DnsLog.queried_at <= until)
        return q

    counts_q = _apply_filters(
        select(
            func.count().label("total"),
            func.count().filter(DnsLog.blocked.is_(True)).label("blocked"),
        )
    )
    counts_row = (await session.execute(counts_q)).one()

    top_q = (
        _apply_filters(
            select(
                DnsLog.domain,
                func.count().label("query_count"),
                func.count().filter(DnsLog.blocked.is_(True)).label("blocked_count"),
            )
        )
        .group_by(DnsLog.domain)
        .order_by(func.count().desc())
        .limit(top_n)
    )
    top_rows = (await session.execute(top_q)).all()
    top_domains = [
        DomainStat(
            domain=row.domain, count=row.query_count, blocked_count=row.blocked_count
        )
        for row in top_rows
    ]

    return DataResponse(
        data=DNSStats(
            total=counts_row.total, blocked=counts_row.blocked, top_domains=top_domains
        )
    )
