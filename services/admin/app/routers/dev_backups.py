import json
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated, Any, cast

from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel, Field
from sqlalchemy import desc, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import require_dev
from app.database import get_session
from app.models.audit_event import AuditEvent
from app.models.system_setting import SystemSetting
from app.models.user import User
from app.schemas import DataResponse

router = APIRouter(prefix="/api/dev/backups", tags=["dev-backups"])

_BACKUP_ACTIONS = {
    "backup.requested",
    "backup.started",
    "backup.succeeded",
    "backup.failed",
}
_RUNTIME_KEY = "backup_runtime"
_RUNTIME_ONLINE_WINDOW = timedelta(minutes=3)
_FRESHNESS_LIMIT = timedelta(hours=7)
_RUNNING_WINDOW = timedelta(hours=2)
_SCHEDULE_HOURS_UTC = (0, 6, 12, 18)


class BackupStatus(BaseModel):
    healthy: bool
    configured: bool = False
    worker_online: bool = False
    worker_last_seen_at: datetime | None = None
    scheduler_enabled: bool = False
    watchdog_enabled: bool = False
    request_worker_enabled: bool = False
    missing_configuration: list[str] = Field(default_factory=list)
    latest_success_at: datetime | None = None
    latest_snapshot_key: str | None = None
    latest_success_trigger: str | None = None
    latest_failure_at: datetime | None = None
    latest_failure_exit_code: int | None = None
    latest_event: str | None = None
    latest_event_at: datetime | None = None
    queued_requests: int = 0
    running: bool = False
    freshness_seconds: int | None = None
    next_scheduled_at: datetime
    schedule_utc: str = "00:15, 06:15, 12:15, 18:15 UTC"


class BackupRequestResponse(BaseModel):
    request_id: uuid.UUID
    status: str = "queued"


def _details(event: AuditEvent | None) -> dict[str, Any]:
    if event is None or not event.details:
        return {}
    try:
        value = json.loads(event.details)
    except (TypeError, ValueError):
        return {}
    return value if isinstance(value, dict) else {}


def _next_scheduled_at(now: datetime) -> datetime:
    now = now.astimezone(UTC)
    for hour in _SCHEDULE_HOURS_UTC:
        candidate = now.replace(hour=hour, minute=15, second=0, microsecond=0)
        if candidate > now:
            return candidate
    tomorrow = now + timedelta(days=1)
    return tomorrow.replace(hour=0, minute=15, second=0, microsecond=0)


def _event_state(events: list[AuditEvent], now: datetime) -> tuple[int, bool]:
    started_ids = {
        event.target_id
        for event in events
        if event.action == "backup.started" and event.target_id
    }
    terminal_ids = {
        event.target_id
        for event in events
        if event.action in {"backup.succeeded", "backup.failed"} and event.target_id
    }
    queued = sum(
        1
        for event in events
        if event.action == "backup.requested"
        and event.target_id
        and event.target_id not in started_ids
    )
    running = any(
        event.action == "backup.started"
        and event.target_id
        and event.target_id not in terminal_ids
        and now - event.created_at.astimezone(UTC) <= _RUNNING_WINDOW
        for event in events
    )
    return queued, running


async def _recent_events(session: AsyncSession) -> list[AuditEvent]:
    result = await session.execute(
        select(AuditEvent)
        .where(AuditEvent.action.in_(_BACKUP_ACTIONS))
        .order_by(desc(AuditEvent.created_at))
        .limit(250)
    )
    return list(result.scalars().all())


async def _runtime_setting(session: AsyncSession) -> SystemSetting | None:
    result = await session.execute(
        select(SystemSetting).where(SystemSetting.key == _RUNTIME_KEY)
    )
    return result.scalar_one_or_none()


def _runtime_value(runtime: SystemSetting | None) -> dict[str, Any]:
    if runtime is None or not isinstance(runtime.value, dict):
        return {}
    return runtime.value


@router.get("", response_model=DataResponse[BackupStatus])
@limiter.limit("60/minute")
async def get_backup_status(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[BackupStatus]:
    del dev
    now = datetime.now(UTC)
    events = await _recent_events(session)
    runtime = await _runtime_setting(session)

    latest_event = events[0] if events else None
    latest_success = next(
        (event for event in events if event.action == "backup.succeeded"), None
    )
    latest_failure = next(
        (event for event in events if event.action == "backup.failed"), None
    )
    queued, running = _event_state(events, now)

    runtime_value = _runtime_value(runtime)
    configured = bool(runtime_value.get("configured", False))
    scheduler_enabled = bool(runtime_value.get("scheduler_enabled", False))
    watchdog_enabled = bool(runtime_value.get("watchdog_enabled", False))
    request_worker_enabled = bool(runtime_value.get("request_worker_enabled", False))
    raw_missing = runtime_value.get("missing_configuration", [])
    missing_configuration = (
        [str(item) for item in raw_missing if str(item)]
        if isinstance(raw_missing, list)
        else []
    )
    worker_last_seen_at = cast(
        datetime | None,
        runtime.updated_at if runtime is not None else None,
    )
    worker_online = bool(
        worker_last_seen_at is not None
        and now - worker_last_seen_at.astimezone(UTC) <= _RUNTIME_ONLINE_WINDOW
    )

    freshness_seconds: int | None = None
    latest_snapshot_key: str | None = None
    latest_success_trigger: str | None = None
    if latest_success is not None:
        freshness_seconds = max(
            0,
            int((now - latest_success.created_at.astimezone(UTC)).total_seconds()),
        )
        success_details = _details(latest_success)
        snapshot_key = success_details.get("snapshot_key")
        trigger = success_details.get("trigger")
        if isinstance(snapshot_key, str) and snapshot_key:
            latest_snapshot_key = snapshot_key
        if isinstance(trigger, str) and trigger:
            latest_success_trigger = trigger

    failure_details = _details(latest_failure)
    exit_code = failure_details.get("exit_code")
    latest_failure_exit_code = exit_code if isinstance(exit_code, int) else None

    healthy = bool(
        configured
        and worker_online
        and scheduler_enabled
        and watchdog_enabled
        and request_worker_enabled
        and freshness_seconds is not None
        and freshness_seconds <= int(_FRESHNESS_LIMIT.total_seconds())
    )

    return DataResponse(
        data=BackupStatus(
            healthy=healthy,
            configured=configured,
            worker_online=worker_online,
            worker_last_seen_at=worker_last_seen_at,
            scheduler_enabled=scheduler_enabled,
            watchdog_enabled=watchdog_enabled,
            request_worker_enabled=request_worker_enabled,
            missing_configuration=missing_configuration,
            latest_success_at=latest_success.created_at if latest_success else None,
            latest_snapshot_key=latest_snapshot_key,
            latest_success_trigger=latest_success_trigger,
            latest_failure_at=latest_failure.created_at if latest_failure else None,
            latest_failure_exit_code=latest_failure_exit_code,
            latest_event=latest_event.action if latest_event else None,
            latest_event_at=latest_event.created_at if latest_event else None,
            queued_requests=queued,
            running=running,
            freshness_seconds=freshness_seconds,
            next_scheduled_at=_next_scheduled_at(now),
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
    now = datetime.now(UTC)
    events = await _recent_events(session)
    queued, running = _event_state(events, now)
    if running:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="A backup is already running",
        )
    if queued:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="A backup request is already queued",
        )

    runtime = await _runtime_setting(session)
    runtime_value = _runtime_value(runtime)
    worker_online = bool(
        runtime is not None
        and runtime.updated_at is not None
        and now - runtime.updated_at.astimezone(UTC) <= _RUNTIME_ONLINE_WINDOW
    )
    if not worker_online or not bool(runtime_value.get("request_worker_enabled", False)):
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="The backup request worker is offline",
        )

    configured = bool(runtime_value.get("configured", False))
    if not configured:
        raw_missing = runtime_value.get("missing_configuration", [])
        missing = (
            [str(item) for item in raw_missing if str(item)]
            if isinstance(raw_missing, list)
            else []
        )
        suffix = f": {', '.join(missing)}" if missing else ""
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail=f"Backup configuration is incomplete{suffix}",
        )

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
