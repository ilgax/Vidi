import uuid
from datetime import datetime
from typing import Annotated, Literal

from fastapi import APIRouter, Depends, Query, Request
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.user import User
from app.schemas import DataResponse
from app.services.activity import (
    ActivityScope,
    activity_range,
    authorize_scope,
    read_activity,
)

router = APIRouter(prefix="/api/teacher/activity", tags=["teacher-activity"])


@router.get("/recent")
@limiter.limit("100/minute")
async def recent_activity(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: uuid.UUID,
):
    scope = ActivityScope(device_id=device_id)
    await authorize_scope(session, teacher, scope)
    # No date cutoff: the five most recent retained events, including quiet devices.
    page = await read_activity(session, teacher, scope, limit=5)
    return DataResponse(data={"items": page["items"]})


@router.get("")
@limiter.limit("100/minute")
async def activity(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: uuid.UUID | None = None,
    student_id: uuid.UUID | None = None,
    group_id: uuid.UUID | None = None,
    kind: Literal["overview", "network", "blocks"] = "overview",
    since: datetime | None = None,
    until: datetime | None = None,
    before: str | None = None,
    limit: Annotated[int, Query(ge=1, le=100)] = 50,
):
    scope = ActivityScope(device_id, student_id, group_id)
    start, end = activity_range(since, until)
    await authorize_scope(session, teacher, scope)
    return DataResponse(
        data=await read_activity(
            session,
            teacher,
            scope,
            kind=kind,
            start=start,
            end=end,
            before=before,
            limit=limit,
        )
    )


@router.get("/network-summary")
@limiter.limit("100/minute")
async def network_summary(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: uuid.UUID | None = None,
    student_id: uuid.UUID | None = None,
    group_id: uuid.UUID | None = None,
    since: datetime | None = None,
    until: datetime | None = None,
):
    from sqlalchemy import func, select

    from app.models.device import Device
    from app.models.ios_relay import RelayActivity
    from app.services.activity import scope_predicates

    scope = ActivityScope(device_id, student_id, group_id)
    start, end = activity_range(since, until)
    await authorize_scope(session, teacher, scope)

    def scoped(query):
        return (
            query.select_from(RelayActivity)
            .join(Device, Device.id == RelayActivity.device_id)
            .join(User, User.id == Device.student_id)
            .where(
                *scope_predicates(teacher, scope),
                RelayActivity.last_seen >= start,
                RelayActivity.last_seen < end,
            )
        )

    totals = (
        (
            await session.execute(
                scoped(
                    select(
                        func.coalesce(func.sum(RelayActivity.uploaded), 0).label(
                            "uploaded"
                        ),
                        func.coalesce(func.sum(RelayActivity.downloaded), 0).label(
                            "downloaded"
                        ),
                    )
                )
            )
        )
        .mappings()
        .one()
    )
    destination = func.coalesce(
        func.nullif(RelayActivity.hostname, ""), RelayActivity.destination_ip
    )
    destinations = (
        (
            await session.execute(
                scoped(
                    select(
                        destination.label("name"),
                        func.sum(RelayActivity.uploaded).label("uploaded"),
                        func.sum(RelayActivity.downloaded).label("downloaded"),
                        func.sum(RelayActivity.connections).label("connections"),
                        func.sum(RelayActivity.blocked).label("blocked"),
                    )
                )
                .group_by(destination)
                .order_by(
                    func.sum(RelayActivity.uploaded + RelayActivity.downloaded).desc(),
                    destination,
                )
                .limit(20)
            )
        )
        .mappings()
        .all()
    )
    bucket = func.date_trunc(
        "hour" if (end - start).days <= 1 else "day", RelayActivity.bucket_start
    )
    series = (
        (
            await session.execute(
                scoped(
                    select(
                        bucket.label("start"),
                        func.sum(
                            RelayActivity.uploaded + RelayActivity.downloaded
                        ).label("bytes"),
                    )
                )
                .group_by(bucket)
                .order_by(bucket)
            )
        )
        .mappings()
        .all()
    )
    # PostgreSQL sum(bigint) is numeric; Decimal would serialize as a JSON string.
    def integers(row, *names):
        return {**row, **{name: int(row[name] or 0) for name in names}}

    return DataResponse(
        data={
            "totals": integers(totals, "uploaded", "downloaded"),
            "destinations": [
                integers(r, "uploaded", "downloaded", "connections", "blocked")
                for r in destinations
            ],
            "series": [integers(r, "bytes") for r in series],
        }
    )
