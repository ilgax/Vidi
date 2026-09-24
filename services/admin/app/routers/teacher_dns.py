import base64
import binascii
import json
import uuid
from collections.abc import Iterable
from dataclasses import dataclass
from datetime import UTC, date, datetime, time, timedelta
from typing import Annotated, Literal, cast
from zoneinfo import ZoneInfo

from fastapi import APIRouter, Depends, HTTPException, Query, Request
from sqlalchemy import case, func, literal, null, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.browsing_activity import BrowsingActivity
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_device, _get_owned_student
from app.schemas import DataResponse
from app.schemas.browsing_activity import BrowsingActivityPage, BrowsingActivityRead
from app.schemas.dns_log import (
    KNOWN_BLOCK_CATEGORIES,
    DNSActivityBucket,
    DNSBlockBreakdown,
    DNSChart,
    DNSLogPage,
    DNSLogRead,
    DNSStats,
    DomainStat,
)
from app.services.activity import ActivityScope, authorize_scope, scope_predicates

router = APIRouter(prefix="/api/teacher", tags=["teacher-dns"])

DNSChartWindow = Literal["today", "7d", "30d"]
DNSChartGranularity = Literal["hour", "day"]


@dataclass(frozen=True)
class DNSChartRange:
    window: DNSChartWindow
    timezone: str
    range_start: datetime
    range_end: datetime
    generated_at: datetime
    granularity: DNSChartGranularity


def _encode_browsing_activity_cursor(activity: BrowsingActivity) -> str:
    """Encode the stable chronological position of a browsing activity."""
    payload = json.dumps(
        {
            "id": activity.id,
            "started_at": activity.started_at.astimezone(UTC).isoformat(),
        },
        separators=(",", ":"),
        sort_keys=True,
    ).encode("utf-8")
    return base64.urlsafe_b64encode(payload).rstrip(b"=").decode("ascii")


def _decode_browsing_activity_cursor(value: str) -> tuple[datetime, int]:
    """Decode and validate an untrusted browsing activity pagination cursor."""
    try:
        if not value or len(value) > 512:
            raise ValueError("invalid cursor length")
        padded = value + "=" * (-len(value) % 4)
        payload = json.loads(
            base64.b64decode(padded, altchars=b"-_", validate=True).decode("utf-8")
        )
        if not isinstance(payload, dict):
            raise TypeError("cursor payload is not an object")

        activity_id = payload.get("id")
        started_at_value = payload.get("started_at")
        if (
            isinstance(activity_id, bool)
            or not isinstance(activity_id, int)
            or activity_id < 1
            or activity_id > 2**63 - 1
            or not isinstance(started_at_value, str)
        ):
            raise ValueError("invalid cursor fields")

        started_at = datetime.fromisoformat(started_at_value)
        if started_at.tzinfo is None or not 2000 <= started_at.year <= 2100:
            raise ValueError("invalid cursor timestamp")
        return started_at.astimezone(UTC), activity_id
    except (
        binascii.Error,
        UnicodeDecodeError,
        json.JSONDecodeError,
        TypeError,
        ValueError,
    ):
        raise HTTPException(
            status_code=400,
            detail="Invalid browsing activity cursor",
        ) from None


def _build_chart_range(
    window: DNSChartWindow,
    timezone_name: str,
    *,
    now: datetime | None = None,
) -> DNSChartRange:
    """Return the school-local range and aggregation granularity for a chart."""
    timezone = ZoneInfo(timezone_name)
    if now is None:
        local_now = datetime.now(timezone)
    elif now.tzinfo is None:
        local_now = now.replace(tzinfo=timezone)
    else:
        local_now = now.astimezone(timezone)

    day_start = datetime.combine(local_now.date(), time.min, tzinfo=timezone)
    next_day_start = datetime.combine(
        local_now.date() + timedelta(days=1), time.min, tzinfo=timezone
    )
    if window == "today":
        return DNSChartRange(
            window=window,
            timezone=timezone_name,
            range_start=day_start,
            range_end=next_day_start,
            generated_at=local_now,
            granularity="hour",
        )

    return DNSChartRange(
        window=window,
        timezone=timezone_name,
        range_start=datetime.combine(
            local_now.date() - timedelta(days=29 if window == "30d" else 6),
            time.min,
            tzinfo=timezone,
        ),
        range_end=next_day_start,
        generated_at=local_now,
        granularity="day",
    )


def _chart_bucket_starts(chart_range: DNSChartRange) -> list[datetime]:
    """Generate local bucket instants, including DST transitions for hourly charts."""
    timezone = ZoneInfo(chart_range.timezone)
    if chart_range.granularity == "day":
        start_date = chart_range.range_start.astimezone(timezone).date()
        end_date = chart_range.range_end.astimezone(timezone).date()
        return [
            datetime.combine(
                start_date + timedelta(days=index), time.min, tzinfo=timezone
            )
            for index in range((end_date - start_date).days)
        ]

    starts: list[datetime] = []
    current = chart_range.range_start
    while current < chart_range.range_end:
        starts.append(current)
        current = (current.astimezone(UTC) + timedelta(hours=1)).astimezone(timezone)
    return starts


def _normalize_activity_start(
    value: datetime | date, chart_range: DNSChartRange
) -> datetime:
    timezone = ZoneInfo(chart_range.timezone)
    if chart_range.granularity == "day":
        if isinstance(value, datetime):
            local_value = (
                value.replace(tzinfo=timezone)
                if value.tzinfo is None
                else value.astimezone(timezone)
            )
            return datetime.combine(local_value.date(), time.min, tzinfo=timezone)
        return datetime.combine(value, time.min, tzinfo=timezone)

    if isinstance(value, datetime):
        if value.tzinfo is None:
            return value.replace(tzinfo=timezone, minute=0, second=0, microsecond=0)
        return value.astimezone(timezone).replace(minute=0, second=0, microsecond=0)
    return datetime.combine(value, time.min, tzinfo=timezone)


def _zero_filled_activity(
    chart_range: DNSChartRange, rows: Iterable[object]
) -> list[DNSActivityBucket]:
    counts = {start: (0, 0) for start in _chart_bucket_starts(chart_range)}
    for row in rows:
        bucket_start = _row_value(row, "bucket_start")
        if not isinstance(bucket_start, (datetime, date)):
            raise TypeError("DNS activity bucket start must be a date or datetime")
        start = _normalize_activity_start(bucket_start, chart_range)
        if start not in counts:
            continue
        total = cast(int | None, _row_value(row, "total"))
        blocked = cast(int | None, _row_value(row, "blocked"))
        counts[start] = (int(total or 0), int(blocked or 0))

    return [
        DNSActivityBucket(
            start=start,
            total=total,
            allowed=total - blocked,
            blocked=blocked,
        )
        for start, (total, blocked) in counts.items()
    ]


def _row_value(row: object, name: str) -> object:
    mapping = getattr(row, "_mapping", None)
    if mapping is not None:
        return mapping[name]
    return getattr(row, name)


@router.get("/browsing-activities", response_model=DataResponse[BrowsingActivityPage])
@limiter.limit("100/minute")
async def list_browsing_activities(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: Annotated[uuid.UUID | None, Query()] = None,
    student_id: Annotated[uuid.UUID | None, Query()] = None,
    group_id: Annotated[uuid.UUID | None, Query()] = None,
    since: Annotated[datetime | None, Query()] = None,
    until: Annotated[datetime | None, Query()] = None,
    limit: Annotated[int, Query(ge=1, le=500)] = 100,
    before: Annotated[str | None, Query()] = None,
) -> DataResponse[BrowsingActivityPage]:
    """Return only confirmed browsing clusters, never raw DNS background traffic."""
    scope = ActivityScope(device_id, student_id, group_id)
    if group_id is not None:
        await authorize_scope(session, teacher, scope)

    if teacher.role != "dev":
        if device_id is not None:
            await _get_owned_device(device_id, teacher, session)
        if student_id is not None:
            await _get_owned_student(student_id, teacher, session)

    query = (
        select(BrowsingActivity)
        .join(Device, Device.id == BrowsingActivity.device_id)
        .join(User, User.id == Device.student_id)
        .order_by(BrowsingActivity.started_at.desc(), BrowsingActivity.id.desc())
    )
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    if before is not None:
        cursor_started_at, cursor_id = _decode_browsing_activity_cursor(before)
        query = query.where(
            (BrowsingActivity.started_at < cursor_started_at)
            | (
                (BrowsingActivity.started_at == cursor_started_at)
                & (BrowsingActivity.id < cursor_id)
            )
        )
    if device_id is not None:
        query = query.where(BrowsingActivity.device_id == device_id)
    if student_id is not None:
        query = query.where(User.id == student_id)
    if since is not None:
        query = query.where(BrowsingActivity.started_at >= since)
    if until is not None:
        query = query.where(BrowsingActivity.started_at <= until)

    query = query.where(*scope_predicates(teacher, scope))
    activities = (await session.execute(query.limit(limit))).scalars().all()
    return DataResponse(
        data=BrowsingActivityPage(
            items=[BrowsingActivityRead.model_validate(item) for item in activities],
            next_cursor=(
                _encode_browsing_activity_cursor(activities[-1])
                if len(activities) == limit
                else None
            ),
        )
    )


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
    if teacher.role != "dev":
        if device_id is not None:
            await _get_owned_device(device_id, teacher, session)
        if student_id is not None:
            await _get_owned_student(student_id, teacher, session)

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
    group_id: Annotated[uuid.UUID | None, Query()] = None,
    since: Annotated[datetime | None, Query()] = None,
    until: Annotated[datetime | None, Query()] = None,
    window: Annotated[DNSChartWindow | None, Query()] = None,
    top_n: Annotated[int, Query(ge=1, le=50)] = 10,
) -> DataResponse[DNSStats]:
    if window is not None and (since is not None or until is not None):
        raise HTTPException(
            status_code=422,
            detail="window cannot be combined with since or until",
        )

    scope = ActivityScope(device_id, student_id, group_id)
    if group_id is not None:
        await authorize_scope(session, teacher, scope)

    if teacher.role != "dev":
        if device_id is not None:
            await _get_owned_device(device_id, teacher, session)
        if student_id is not None:
            await _get_owned_student(student_id, teacher, session)

    chart_range = (
        _build_chart_range(window, settings.SCHOOL_TIMEZONE)
        if window is not None
        else None
    )
    effective_since = chart_range.range_start if chart_range is not None else since
    effective_until = chart_range.generated_at if chart_range is not None else until

    def _apply_filters(q, *, cutoff: int | None = None):
        q = q.join(Device, Device.id == DnsLog.device_id).join(
            User, User.id == Device.student_id
        )
        if teacher.role != "dev":
            q = q.where(User.created_by == teacher.id)
        if device_id is not None:
            q = q.where(DnsLog.device_id == device_id)
        if student_id is not None:
            q = q.where(User.id == student_id)
        if effective_since is not None:
            q = q.where(DnsLog.queried_at >= effective_since)
        if effective_until is not None:
            q = q.where(DnsLog.queried_at <= effective_until)
        if cutoff is not None:
            q = q.where(DnsLog.id <= cutoff)
        return q.where(*scope_predicates(teacher, scope))

    cutoff: int | None = None
    if chart_range is not None:
        cutoff_q = _apply_filters(select(func.max(DnsLog.id).label("through_log_id")))
        cutoff = (await session.execute(cutoff_q)).scalar_one_or_none()
        if cutoff is None:
            return DataResponse(
                data=DNSStats(
                    total=0,
                    blocked=0,
                    top_domains=[],
                    chart=DNSChart(
                        window=chart_range.window,
                        timezone=chart_range.timezone,
                        range_start=chart_range.range_start,
                        range_end=chart_range.range_end,
                        generated_at=chart_range.generated_at,
                        granularity=chart_range.granularity,
                        through_log_id=None,
                        activity=_zero_filled_activity(chart_range, []),
                        breakdown=[],
                    ),
                )
            )

    counts_q = _apply_filters(
        select(
            func.count().label("total"),
            func.count().filter(DnsLog.blocked.is_(True)).label("blocked"),
        ),
        cutoff=cutoff,
    )
    counts_row = (await session.execute(counts_q)).one()

    top_q = (
        _apply_filters(
            select(
                DnsLog.domain,
                func.count().label("query_count"),
                func.count().filter(DnsLog.blocked.is_(True)).label("blocked_count"),
            ),
            cutoff=cutoff,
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

    chart: DNSChart | None = None
    if chart_range is not None:
        local_queried_at = func.timezone(chart_range.timezone, DnsLog.queried_at)
        activity_bucket = func.date_trunc(chart_range.granularity, local_queried_at)

        activity_q = (
            _apply_filters(
                select(
                    activity_bucket.label("bucket_start"),
                    func.count().label("total"),
                    func.count().filter(DnsLog.blocked.is_(True)).label("blocked"),
                ),
                cutoff=cutoff,
            )
            .group_by(activity_bucket)
            .order_by(activity_bucket)
        )
        activity_rows = (await session.execute(activity_q)).all()

        primary_category = DnsLog.block_categories[0].as_string()
        is_manual = DnsLog.block_reason == "manual"
        is_known_category = primary_category.in_(KNOWN_BLOCK_CATEGORIES)
        kind = case(
            (is_manual, literal("manual")),
            (is_known_category, literal("category")),
            else_=literal("other"),
        )
        category_id = case(
            (is_manual, null()),
            (is_known_category, primary_category),
            else_=null(),
        )
        breakdown_q = (
            _apply_filters(
                select(
                    kind.label("kind"),
                    category_id.label("category_id"),
                    func.count().label("count"),
                ),
                cutoff=cutoff,
            )
            .where(DnsLog.blocked.is_(True))
            .group_by(kind, category_id)
            .order_by(kind, category_id)
        )
        breakdown_rows = (await session.execute(breakdown_q)).all()

        chart = DNSChart(
            window=chart_range.window,
            timezone=chart_range.timezone,
            range_start=chart_range.range_start,
            range_end=chart_range.range_end,
            generated_at=chart_range.generated_at,
            granularity=chart_range.granularity,
            through_log_id=cutoff,
            activity=_zero_filled_activity(chart_range, activity_rows),
            breakdown=[
                DNSBlockBreakdown(
                    kind=cast(
                        Literal["category", "manual", "other"],
                        _row_value(row, "kind"),
                    ),
                    category_id=cast(str | None, _row_value(row, "category_id")),
                    count=int(cast(int, _row_value(row, "count"))),
                )
                for row in breakdown_rows
            ],
        )

    return DataResponse(
        data=DNSStats(
            total=counts_row.total,
            blocked=counts_row.blocked,
            top_domains=top_domains,
            chart=chart,
        )
    )
