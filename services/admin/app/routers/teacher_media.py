import base64
import binascii
import json
import re
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Query, Request, Response
from sqlalchemy import exists, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.device import Device
from app.models.media_activity import (
    MediaActivity,
    MediaActivityAsset,
    MediaActivityInterval,
)
from app.models.user import User
from app.routers._teacher_helpers import _assert_filters_owned, _get_owned_device
from app.schemas import DataResponse
from app.schemas.media_activity import (
    MediaActivityPage,
    MediaActivityRead,
    MediaActivitySummary,
    MediaAppTotal,
)
from app.services.activity import ActivityScope, authorize_scope, scope_predicates
from app.services.media_activity import app_totals, clip_interval, clips_for_activity

router = APIRouter(prefix="/api/teacher", tags=["teacher-media"])

# Media Activity follows the existing 30-day activity retention default when a
# caller omits an explicit range.
DEFAULT_MEDIA_RANGE = timedelta(days=30)


def _as_utc(value: datetime) -> datetime:
    if value.tzinfo is None:
        return value.replace(tzinfo=UTC)
    return value.astimezone(UTC)


def _encode_media_cursor(activity: MediaActivity) -> str:
    payload = json.dumps(
        {
            "id": str(activity.id),
            "last_ended_at": activity.last_ended_at.astimezone(UTC).isoformat(),
        },
        separators=(",", ":"),
        sort_keys=True,
    ).encode("utf-8")
    return base64.urlsafe_b64encode(payload).rstrip(b"=").decode("ascii")


def _decode_media_cursor(value: str) -> tuple[datetime, uuid.UUID]:
    try:
        if not value or len(value) > 512:
            raise ValueError("invalid cursor length")
        padded = value + "=" * (-len(value) % 4)
        payload = json.loads(
            base64.b64decode(padded, altchars=b"-_", validate=True).decode("utf-8")
        )
        if not isinstance(payload, dict):
            raise TypeError("cursor payload is not an object")

        raw_id = payload.get("id")
        raw_last_ended_at = payload.get("last_ended_at")
        if not isinstance(raw_id, str) or not isinstance(raw_last_ended_at, str):
            raise TypeError("invalid cursor fields")
        activity_id = uuid.UUID(raw_id)
        last_ended_at = datetime.fromisoformat(raw_last_ended_at)
        if last_ended_at.tzinfo is None or not 2000 <= last_ended_at.year <= 2100:
            raise ValueError("invalid cursor timestamp")
        return last_ended_at.astimezone(UTC), activity_id
    except (
        binascii.Error,
        UnicodeDecodeError,
        json.JSONDecodeError,
        TypeError,
        ValueError,
    ):
        raise HTTPException(
            status_code=400,
            detail="Invalid media activity cursor",
        ) from None


def _hide_content_details(item: MediaActivityRead) -> None:
    """Teachers see the app and AI category; titles and artwork stay dev-only."""
    item.title = None
    item.creator = None
    item.subtitle = None
    item.artwork_sha256 = None


@router.get("/media-activities", response_model=DataResponse[MediaActivityPage])
@limiter.limit("100/minute")
async def list_media_activities(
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
) -> DataResponse[MediaActivityPage]:
    """Return device-observed media activity with seen union-of-interval totals."""
    range_end = _as_utc(until) if until is not None else datetime.now(UTC)
    range_start = (
        _as_utc(since) if since is not None else range_end - DEFAULT_MEDIA_RANGE
    )
    if range_start >= range_end:
        raise HTTPException(status_code=400, detail="Invalid media activity range")

    await _assert_filters_owned(session, teacher, device_id, student_id)

    scope = ActivityScope(device_id, student_id, group_id)
    if group_id is not None:
        await authorize_scope(session, teacher, scope)

    interval_in_range = exists().where(
        MediaActivityInterval.media_activity_id == MediaActivity.id,
        MediaActivityInterval.ended_at > range_start,
        MediaActivityInterval.started_at < range_end,
    )
    query = (
        select(MediaActivity)
        .join(Device, Device.id == MediaActivity.device_id)
        .join(User, User.id == Device.student_id)
        .where(interval_in_range)
        .order_by(MediaActivity.last_ended_at.desc(), MediaActivity.id.desc())
    )
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    if before is not None:
        cursor_last_ended_at, cursor_id = _decode_media_cursor(before)
        query = query.where(
            (MediaActivity.last_ended_at < cursor_last_ended_at)
            | (
                (MediaActivity.last_ended_at == cursor_last_ended_at)
                & (MediaActivity.id < cursor_id)
            )
        )
    if device_id is not None:
        query = query.where(MediaActivity.device_id == device_id)
    if student_id is not None:
        query = query.where(User.id == student_id)

    query = query.where(*scope_predicates(teacher, scope))
    activities = (await session.execute(query.limit(limit))).scalars().all()

    clips: dict[uuid.UUID, list[tuple[datetime, datetime]]] = {}
    if activities:
        interval_rows = (
            await session.execute(
                select(
                    MediaActivityInterval.media_activity_id,
                    MediaActivityInterval.started_at,
                    MediaActivityInterval.ended_at,
                ).where(
                    MediaActivityInterval.media_activity_id.in_(
                        [activity.id for activity in activities]
                    ),
                    MediaActivityInterval.ended_at > range_start,
                    MediaActivityInterval.started_at < range_end,
                )
            )
        ).all()
        for activity_row_id, started_at, ended_at in interval_rows:
            clips.setdefault(activity_row_id, []).append(
                (_as_utc(started_at), _as_utc(ended_at))
            )

    items: list[MediaActivityRead] = []
    for activity in activities:
        item = MediaActivityRead.model_validate(activity)
        if teacher.role != "dev":
            _hide_content_details(item)
        item.playing_ms = clips_for_activity(
            clips.get(activity.id, []), range_start, range_end
        )
        items.append(item)

    summary_query = (
        select(
            MediaActivity.package_name,
            MediaActivity.app_name,
            MediaActivity.device_id,
            MediaActivity.app_icon_sha256,
            MediaActivityInterval.started_at,
            MediaActivityInterval.ended_at,
        )
        .join(
            MediaActivity, MediaActivity.id == MediaActivityInterval.media_activity_id
        )
        .join(Device, Device.id == MediaActivity.device_id)
        .join(User, User.id == Device.student_id)
        .where(
            MediaActivityInterval.ended_at > range_start,
            MediaActivityInterval.started_at < range_end,
        )
    )
    if teacher.role != "dev":
        summary_query = summary_query.where(User.created_by == teacher.id)
    if device_id is not None:
        summary_query = summary_query.where(MediaActivity.device_id == device_id)
    if student_id is not None:
        summary_query = summary_query.where(User.id == student_id)

    summary_query = summary_query.where(*scope_predicates(teacher, scope))
    summary_rows = (await session.execute(summary_query)).all()
    clipped_rows: list[tuple[str, str, datetime, datetime]] = []
    icons: dict[str, tuple[datetime, uuid.UUID, str]] = {}
    for (
        package_name,
        app_name,
        icon_device,
        icon_hash,
        started_at,
        ended_at,
    ) in summary_rows:
        if icon_hash and re.fullmatch(r"[0-9a-f]{64}", icon_hash):
            candidate = (_as_utc(ended_at), icon_device, icon_hash)
            if package_name not in icons or candidate > icons[package_name]:
                icons[package_name] = candidate
        clipped = clip_interval(
            _as_utc(started_at), _as_utc(ended_at), range_start, range_end
        )
        if clipped is not None:
            clipped_rows.append((package_name, app_name, clipped[0], clipped[1]))
    total_playing_ms, totals = app_totals(clipped_rows)

    return DataResponse(
        data=MediaActivityPage(
            items=items,
            next_cursor=(
                _encode_media_cursor(activities[-1])
                if len(activities) == limit
                else None
            ),
            summary=MediaActivitySummary(
                total_playing_ms=total_playing_ms,
                apps=[
                    MediaAppTotal(
                        package_name=package_name,
                        app_name=app_name,
                        playing_ms=playing_ms,
                        icon_device_id=icons[package_name][1]
                        if package_name in icons
                        else None,
                        app_icon_sha256=icons[package_name][2]
                        if package_name in icons
                        else None,
                    )
                    for package_name, app_name, playing_ms in totals
                ],
            ),
        )
    )


@router.get("/media-assets/{device_id}/{sha256}")
async def get_media_asset(
    device_id: uuid.UUID,
    sha256: str,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> Response:
    if not re.fullmatch(r"[0-9a-f]{64}", sha256):
        raise HTTPException(status_code=400, detail="Invalid media asset hash")
    if teacher.role != "dev":
        await _get_owned_device(device_id, teacher, session)
        # Artwork shows what was played; teachers may only load app icons.
        is_app_icon = await session.scalar(
            select(
                exists().where(
                    MediaActivity.device_id == device_id,
                    MediaActivity.app_icon_sha256 == sha256,
                )
            )
        )
        if not is_app_icon:
            raise HTTPException(status_code=404, detail="Media asset not found")
    asset = await session.get(MediaActivityAsset, (device_id, sha256))
    if asset is None:
        raise HTTPException(status_code=404, detail="Media asset not found")
    return Response(
        content=asset.body,
        media_type=asset.mime_type,
        headers={
            "X-Content-Type-Options": "nosniff",
            # The HTTP cache outlives auth/impersonation contexts; only the
            # dashboard's scoped in-memory cache may reuse artwork responses.
            "Cache-Control": "private, no-store",
        },
    )
