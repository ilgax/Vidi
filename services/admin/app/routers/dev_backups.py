import json
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated, Any

from fastapi import APIRouter, Depends, Request, status
from pydantic import BaseModel
from sqlalchemy import desc, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import require_dev
from app.database import get_session
from app.models.audit_event import AuditEvent
from app.models.user import User
from app.schemas import DataResponse

router = APIRouter(prefix="/api/dev/backups", tags=["dev-backups"])

_BACKUP_ACTIONS = {
    "backup.requested",
    "backup.started",
    "backup.succeeded",
    "backup.failed",
}


class BackupStatus(BaseModel):
    healthy: bool
    latest_success_at: datetime | None = None
    latest_snapshot_key: str | None = None
    latest_event: str | None = None
    latest_event_at: datetime | None = None
    queued_requests: int = 0
    running: bool = False
    freshness_seconds: int | None = None


class BackupRequestResponse(BaseModel):
    request_id: uuid.UUID
    status: str = "queued"


def _details(event: AuditEvent) -> dict[str, Any]:
    if not event.details:
        return {}
    try:
        value = json.loads(event.details)
    except (TypeError, ValueError):
        return {}
    return value if isinstance(value, dict) else {}


@router.get("", response_model=DataResponse[BackupStatus])
@limiter.limit("60/minute")
async def get_backup_status(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[BackupStatus]:
    result = await session.execute(
        select(AuditEvent)
        .where(AuditEvent.action.in_(_BACKUP_ACTIONS))
        .order_by(desc(AuditEvent.created_at))
        .limit(250)
    )
    events = list(result.scalars().all())

    latest_event = events[0] if events else None
    latest_success = next((e for e in events if e.action == "backup.succeeded"), None)

    started_ids = {
        e.target_id for e in events if e.action == "backup.started" and e.target_id
    }
    queued = sum(
        1
        for e in events
        if e.action == "backup.requested"
        and e.target_id
        and e.target_id not in started_ids
    )

    terminal_ids = {
        e.target_id
        for e in events
        if e.action in {"backup.succeeded", "backup.failed"} and e.target_id
    }
    running = any(
        e.action == "backup.started"
        and e.target_id
        and e.target_id not in terminal_ids
        for e in events
    )

    freshness_seconds: int | None = None
    healthy = False
    latest_snapshot_key: str | None = None
    if latest_success is not None:
        freshness_seconds = max(
            0,
            int((datetime.now(UTC) - latest_success.created_at).total_seconds()),
        )
        healthy = freshness_seconds <= int(timedelta(hours=7).total_seconds())
        snapshot_key = _details(latest_success).get("snapshot_key")
        if isinstance(snapshot_key, str) and snapshot_key:
            latest_snapshot_key = snapshot_key

    return DataResponse(
        data=BackupStatus(
            healthy=healthy,
            latest_success_at=latest_success.created_at if latest_success else None,
            latest_snapshot_key=latest_snapshot_key,
            latest_event=latest_event.action if latest_event else None,
            latest_event_at=latest_event.created_at if latest_event else None,
            queued_requests=queued,
            running=running,
            freshness_seconds=freshness_seconds,
        )
    )


@router.post(
    "",
    response_model=DataResponse[BackupRequestResponse],
    status_code=status.HTTP_202_ACCEPTED,
)
@limiter.limit("5/minute")
async def request_backup(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[BackupRequestResponse]:
    request_id = uuid.uuid4()
    await audit(
        session,
        actor=dev,
        action="backup.requested",
        target_type="backup",
        target_id=str(request_id),
        details={"trigger": "manual"},
    )
    return DataResponse(data=BackupRequestResponse(request_id=request_id))
