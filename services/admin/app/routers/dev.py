import logging
import re
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated

import httpx
from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import delete, func, or_, select, update
from sqlalchemy.ext.asyncio import AsyncSession

from app.core import runtime_settings
from app.core.audit import audit
from app.core.ios_dns import IOS_DNS_KEY, configuration_response, current_ios_dns
from app.core.limiter import limiter
from app.core.login_identity import (
    commit_login_identity,
    ensure_login_name_available,
    normalize_login_name,
)
from app.core.permissions import require_dev
from app.core.security import hash_password
from app.core.teacher_lifecycle import lifecycle_event, purge_teacher_data
from app.database import get_session
from app.models.audit_event import AuditEvent
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.system_setting import SystemSetting
from app.models.user import User
from app.models.user_fcm_token import UserFcmToken
from app.schemas import DataResponse
from app.schemas.ios_dns import IOSDNSConfig

logger = logging.getLogger(__name__)
router = APIRouter(prefix="/api/dev", tags=["dev"])


@router.get("/ios-dns-config", response_model=DataResponse[dict])
async def get_ios_dns_configuration(
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    return DataResponse(data=configuration_response(await current_ios_dns(session)))


@router.post("/ios-dns-config/preview", response_model=DataResponse[dict])
async def preview_ios_dns_configuration(
    body: IOSDNSConfig,
    teacher: Annotated[User, Depends(require_dev)],
) -> DataResponse[dict]:
    return DataResponse(data=configuration_response(body))


@router.put("/ios-dns-config", response_model=DataResponse[dict])
async def save_ios_dns_configuration(
    body: IOSDNSConfig,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    from sqlalchemy.dialects.postgresql import insert

    response = configuration_response(body)
    value = body.model_dump(mode="json")
    statement = insert(SystemSetting).values(key=IOS_DNS_KEY, value=value)
    await session.execute(statement.on_conflict_do_update(
        index_elements=[SystemSetting.key], set_={"value": value, "updated_at": func.now()},
    ))
    await session.commit()
    await audit(session, actor=dev, action="ios_dns.default_updated", target_type="system_setting",
                target_id=IOS_DNS_KEY, details={"config": value})
    return DataResponse(data=response)


def _server_settings_response() -> dict:
    return {
        "refresh_seconds": int(runtime_settings.REFRESH_INTERVAL),
        "settings": [
            {
                "key": key,
                "group": spec.group,
                "kind": spec.kind,
                "services": list(spec.services),
                "live": spec.live,
                "value": runtime_settings.get(key),
                "source": runtime_settings.source(key),
                "env_value": runtime_settings.env_value(key),
                "default": spec.default,
            }
            for key, spec in runtime_settings.SPECS.items()
        ],
    }


class ServerSettingsUpdate(BaseModel):
    # A null value removes the dashboard value, so .env or the default applies.
    changes: dict[str, object | None] = Field(min_length=1, max_length=50)


@router.get("/server-settings", response_model=DataResponse[dict])
async def get_server_settings(
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    runtime_settings.replace_cache(await runtime_settings.load(session))
    return DataResponse(data=_server_settings_response())


@router.put("/server-settings", response_model=DataResponse[dict])
async def save_server_settings(
    body: ServerSettingsUpdate,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    from sqlalchemy.dialects.postgresql import insert

    unknown = sorted(set(body.changes) - runtime_settings.SPECS.keys())
    if unknown:
        raise HTTPException(422, f"Unknown setting: {unknown[0]}")
    errors = {}
    parsed: dict[str, object | None] = {}
    for key, value in body.changes.items():
        if value is None:
            parsed[key] = None
            continue
        try:
            parsed[key] = runtime_settings.parse(key, value)
        except (TypeError, ValueError) as exc:
            errors[key] = str(exc)
    if errors:
        raise HTTPException(422, {"errors": errors})

    # Lock the row so concurrent saves of different keys do not drop each other.
    row = await session.scalar(
        select(SystemSetting)
        .where(SystemSetting.key == runtime_settings.RUNTIME_SETTINGS_KEY)
        .with_for_update()
    )
    current = runtime_settings.clean(row.value if row else {})
    before = dict(current)
    for key, value in parsed.items():
        if value is None:
            current.pop(key, None)
        else:
            current[key] = value
    statement = insert(SystemSetting).values(
        key=runtime_settings.RUNTIME_SETTINGS_KEY, value=current
    )
    await session.execute(statement.on_conflict_do_update(
        index_elements=[SystemSetting.key], set_={"value": current, "updated_at": func.now()},
    ))
    await session.commit()
    runtime_settings.replace_cache(current)
    changed = {
        key: {"from": before.get(key), "to": current.get(key)}
        for key in parsed
        if before.get(key) != current.get(key)
    }
    await audit(session, actor=dev, action="server_settings.updated", target_type="system_setting",
                target_id=runtime_settings.RUNTIME_SETTINGS_KEY, details={"changes": changed})
    return DataResponse(data=_server_settings_response())


@router.get("/operations", response_model=DataResponse[dict])
async def operations_configuration(
    dev: Annotated[User, Depends(require_dev)],
) -> DataResponse[dict]:
    from urllib.parse import urlsplit

    origin = str(runtime_settings.get("OPS_PUBLIC_ORIGIN")).rstrip("/")
    parsed = urlsplit(origin)
    if origin and (
        parsed.scheme != "https"
        or not parsed.hostname
        or parsed.username
        or parsed.path
        or parsed.query
        or parsed.fragment
    ):
        raise HTTPException(503, "Operations origin is invalid")
    return DataResponse(data={"origin": origin or None})


class DNSMetrics(BaseModel):
    available: bool = False
    observed_at: datetime | None = None
    cache_size: int | None = None
    cache_hits: int | None = None
    cache_misses: int | None = None
    cache_stores: int | None = None
    hit_pct: str | None = None


class BackendMetrics(BaseModel):
    total_devices: int = 0
    active_devices: int = 0
    total_students: int = 0
    total_teachers: int = 0
    open_alerts: int = 0
    recent_logins: int = 0


class MetricsResponse(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    dns: DNSMetrics = DNSMetrics()
    backend: BackendMetrics = BackendMetrics()
    upstream: str = ""


@router.get("/metrics", response_model=DataResponse[MetricsResponse])
@limiter.limit("30/minute")
async def get_metrics(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[MetricsResponse]:
    """Aggregated metrics from DNS plugin and backend."""
    from app.config import settings as _settings

    dns_metrics = DNSMetrics()
    upstream_url = _settings.DNS_PLUGIN_URL

    try:
        async with httpx.AsyncClient(timeout=3.0) as client:
            resp = await client.get(f"{upstream_url}/metrics")
            if resp.status_code == 200:
                data = resp.json()
                if any(
                    type(data.get(key)) is not int or data[key] < 0
                    for key in (
                        "cache_size",
                        "cache_hits",
                        "cache_misses",
                        "cache_stores",
                    )
                ):
                    raise ValueError("Incomplete DNS counter observation")
                dns_metrics = DNSMetrics(
                    available=True,
                    observed_at=datetime.now(UTC),
                    cache_size=data["cache_size"],
                    cache_hits=data["cache_hits"],
                    cache_misses=data["cache_misses"],
                    cache_stores=data["cache_stores"],
                    hit_pct=f"{100 * data['cache_hits'] / max(1, data['cache_hits'] + data['cache_misses']):.1f}",
                )
    except (httpx.HTTPError, ValueError) as exc:
        logger.warning("Failed to fetch DNS metrics: %s", exc)

    now = datetime.now(UTC)
    last_24h = now - timedelta(hours=24)

    devices_result = await session.execute(select(func.count()).select_from(Device))
    total_devices = devices_result.scalar_one()

    active_result = await session.execute(
        select(func.count()).select_from(Device).where(Device.removed_at.is_(None))
    )
    active_devices = active_result.scalar_one()

    students_result = await session.execute(
        select(func.count()).select_from(User).where(User.role == "student")
    )
    total_students = students_result.scalar_one()

    teachers_result = await session.execute(
        select(func.count()).select_from(User).where(User.role == "teacher")
    )
    total_teachers = teachers_result.scalar_one()

    from app.models.alert import Alert

    alerts_result = await session.execute(
        select(func.count()).select_from(Alert).where(Alert.resolved_at.is_(None))
    )
    open_alerts = alerts_result.scalar_one()

    logins_result = await session.execute(
        select(func.count())
        .select_from(EnrollmentToken)
        .where(EnrollmentToken.used_at >= last_24h)
    )
    recent_logins = logins_result.scalar_one()

    return DataResponse(
        data=MetricsResponse(
            dns=dns_metrics,
            backend=BackendMetrics(
                total_devices=total_devices,
                active_devices=active_devices,
                total_students=total_students,
                total_teachers=total_teachers,
                open_alerts=open_alerts,
                recent_logins=recent_logins,
            ),
            upstream=upstream_url,
        )
    )


class UserSummary(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    name: str | None
    surname: str | None
    role: str
    is_active: bool
    student_count: int = 0
    can_purge: bool = False


class TeacherCreate(BaseModel):
    name: str
    surname: str | None = None
    # An empty password would create an account that logs in with no secret.
    password: str = Field(min_length=1, max_length=1024)


class TeacherUpdate(BaseModel):
    name: str | None = None
    surname: str | None = None
    password: str | None = Field(default=None, min_length=1, max_length=1024)
    is_active: bool | None = None


class TeacherRead(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: uuid.UUID
    name: str | None
    surname: str | None
    is_active: bool
    created_at: datetime
    student_count: int


class ActivityItem(BaseModel):
    type: str
    description: str
    at: datetime


async def _get_teacher(
    teacher_id: uuid.UUID, dev_id: uuid.UUID, session: AsyncSession
) -> User:
    result = await session.execute(
        select(User)
        .where(
            User.id == teacher_id,
            User.role == "teacher",
            User.created_by == dev_id,
        )
        .with_for_update()
    )
    teacher = result.scalar_one_or_none()
    if teacher is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Teacher not found"
        )
    return teacher


def _short_id(value: str) -> str:
    return value[:8]


def _activity_from_http(event: AuditEvent) -> ActivityItem:
    path = event.target_id or ""
    method = event.action.removeprefix("teacher.http.").upper()
    parts = [part for part in path.split("/") if part]
    description: str
    activity_type = "audit"

    if event.action.startswith("teacher.dns_retry."):
        result = event.action.removeprefix("teacher.dns_retry.")
        descriptions = {
            "requested": "Teacher requested DNS retry",
            "received": "Device received DNS retry request",
            "checking": "Device checking DNS protection",
            "recovered": "DNS protection recovered",
            "still_degraded": "DNS protection still degraded",
            "expired": "DNS retry request expired while waiting for device",
        }
        activity_type = "dns_retry_" + result
        description = descriptions.get(result, "DNS retry status updated")
    elif event.action.startswith("teacher.vpn_restart."):
        result = event.action.removeprefix("teacher.vpn_restart.")
        descriptions = {
            "requested": "Teacher requested VPN restart",
            "received": "Device received VPN restart request",
            "succeeded": "VPN protection recovered",
            "already_running": "VPN was already running",
            "consent_required": "VPN approval required on device",
            "background_start_restricted": "Open Vidi on device to recover VPN",
            "monitoring_not_expected": "VPN restart skipped: monitoring is paused",
            "expired": "VPN restart request expired while waiting for device",
            "failed": "VPN restart could not complete",
        }
        activity_type = "vpn_restart_" + result
        description = descriptions.get(result, "VPN restart status updated")
    elif path.endswith("/vpn-recovery"):
        activity_type, description = (
            "vpn_restart_action",
            "Requested VPN recovery status",
        )
    elif path.endswith("/dns-retry"):
        activity_type, description = (
            "dns_retry_action",
            "Requested DNS retry status",
        )
    elif path == "/api/teacher/students" and method == "POST":
        activity_type, description = "student_created", "Created a student"
    elif re.fullmatch(r"/api/teacher/students/[^/]+", path):
        student = _short_id(parts[-1])
        if method == "PUT":
            activity_type, description = "student_updated", f"Updated student {student}"
        elif method == "DELETE":
            activity_type, description = (
                "student_deleted",
                f"Deactivated student {student}",
            )
        else:
            description = f"{method} {path}"
    elif re.fullmatch(r"/api/teacher/students/[^/]+/purge", path):
        activity_type, description = (
            "student_purged",
            f"Purged student {_short_id(parts[-2])}",
        )
    elif path == "/api/teacher/tokens" and method == "POST":
        activity_type, description = "token_issued", "Issued an enrollment token"
    elif re.fullmatch(r"/api/teacher/tokens/[^/]+", path) and method == "DELETE":
        activity_type, description = "token_revoked", "Revoked an enrollment token"
    elif path == "/api/teacher/schedules" and method == "POST":
        activity_type, description = "schedule_created", "Created a schedule"
    elif re.fullmatch(r"/api/teacher/schedules/[^/]+", path):
        if method == "PUT":
            activity_type, description = "schedule_updated", "Updated a schedule"
        elif method == "DELETE":
            activity_type, description = "schedule_deleted", "Deleted a schedule"
        else:
            description = f"{method} {path}"
    elif path == "/api/teacher/lock-image" and method == "POST":
        activity_type, description = (
            "lock_image_uploaded",
            "Uploaded a lock-screen image",
        )
    elif re.fullmatch(r"/api/teacher/devices/[^/]+", path):
        device = _short_id(parts[-1])
        if method == "PUT":
            activity_type, description = "device_updated", f"Updated device {device}"
        elif method == "DELETE":
            activity_type, description = "device_removed", f"Removed device {device}"
        else:
            description = f"{method} {path}"
    elif re.fullmatch(r"/api/teacher/devices/[^/]+/purge", path):
        activity_type, description = (
            "device_purged",
            f"Purged device {_short_id(parts[-2])}",
        )
    elif re.fullmatch(r"/api/teacher/devices/[^/]+/lock", path):
        activity_type, description = (
            "device_locked",
            f"Locked device {_short_id(parts[-2])}",
        )
    elif re.fullmatch(r"/api/teacher/devices/[^/]+/unlock", path):
        activity_type, description = (
            "device_unlocked",
            f"Unlocked device {_short_id(parts[-2])}",
        )
    elif "/ios/refresh" in path:
        activity_type, description = (
            "ios_refreshed",
            "Requested an iOS device-status refresh",
        )
    elif "/ios/apps/refresh" in path:
        activity_type, description = (
            "ios_apps_refreshed",
            "Requested an iOS app inventory refresh",
        )
    elif "/ios/reconcile" in path:
        activity_type, description = (
            "ios_reconciled",
            "Reconciled iOS management profiles",
        )
    elif path.endswith("/screen-time/requests"):
        activity_type, description = (
            "screen_time_requested",
            "Requested fresh Screen Time data",
        )
    elif path == "/api/teacher/blocks" and method == "POST":
        activity_type, description = (
            "domain_rule_added",
            "Added or updated a domain rule",
        )
    elif re.fullmatch(r"/api/teacher/blocks/[^/]+", path) and method == "DELETE":
        activity_type, description = "domain_rule_removed", "Removed a domain rule"
    elif path == "/api/teacher/app-blocking/rules" and method == "PUT":
        activity_type, description = "app_rule_updated", "Changed an app-blocking rule"
    elif path.startswith("/api/teacher/categories/") and method == "PUT":
        activity_type = "category_policy_updated"
        description = f"Changed category policy for {parts[-1]}"
    elif path.startswith("/api/teacher/alerts/") and method == "PUT":
        activity_type, description = (
            "alert_updated",
            "Acknowledged or resolved an alert",
        )
    elif path == "/api/teacher/maintenance" and method == "POST":
        activity_type, description = (
            "maintenance_updated",
            "Changed a maintenance setting",
        )
    elif path == "/api/teacher/android-update-policy" and method == "PUT":
        activity_type, description = (
            "android_update_policy_updated",
            "Changed Android update policy",
        )
    else:
        description = f"{method} {path}"

    return ActivityItem(
        type=activity_type, description=description, at=event.created_at
    )


@router.get("/users", response_model=DataResponse[list[UserSummary]])
@limiter.limit("100/minute")
async def list_users(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[UserSummary]]:
    result = await session.execute(
        select(User).where(User.role == "teacher").order_by(User.name)
    )
    users = [user for user in result.scalars().all() if user.role == "teacher"]
    counts = (
        await session.execute(
            select(User.created_by, func.count(User.id))
            .where(User.role == "student")
            .group_by(User.created_by)
        )
    ).all()
    student_counts: dict[uuid.UUID | None, int] = {row[0]: row[1] for row in counts}
    return DataResponse(
        data=[
            UserSummary(
                id=u.id,
                name=u.name,
                surname=u.surname,
                role=u.role,
                is_active=u.is_active,
                student_count=student_counts.get(u.id, 0),
                can_purge=u.role == "teacher"
                and not u.is_active
                and (u.created_by == dev.id or u.created_by is None),
            )
            for u in users
        ]
    )


@router.get("/teachers", response_model=DataResponse[list[TeacherRead]])
@limiter.limit("100/minute")
async def list_teachers(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[TeacherRead]]:
    counts_result = await session.execute(
        select(User.created_by, func.count(User.id))
        .where(User.role == "student", User.created_by.isnot(None))
        .group_by(User.created_by)
    )
    student_counts: dict[uuid.UUID, int] = {
        row[0]: row[1] for row in counts_result.all()
    }

    result = await session.execute(
        select(User)
        .where(User.role == "teacher", User.created_by == dev.id)
        .order_by(User.created_at)
    )
    teachers = result.scalars().all()

    return DataResponse(
        data=[
            TeacherRead(
                id=t.id,
                name=t.name,
                surname=t.surname,
                is_active=t.is_active,
                created_at=t.created_at,
                student_count=student_counts.get(t.id, 0),
            )
            for t in teachers
        ]
    )


@router.post(
    "/teachers",
    response_model=DataResponse[TeacherRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_teacher(
    request: Request,
    body: TeacherCreate,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[TeacherRead]:
    await ensure_login_name_available(session, body.name)
    teacher = User(
        name=normalize_login_name(body.name),
        surname=body.surname,
        password_hash=hash_password(body.password),
        role="teacher",
        created_by=dev.id,
    )
    session.add(teacher)
    await commit_login_identity(session)
    await session.refresh(teacher)
    logger.info("Dev created teacher %s", teacher.id)
    await audit(
        session,
        actor=dev,
        action="teacher.created",
        target_type="user",
        target_id=str(teacher.id),
    )
    return DataResponse(
        data=TeacherRead(
            id=teacher.id,
            name=teacher.name,
            surname=teacher.surname,
            is_active=teacher.is_active,
            created_at=teacher.created_at,
            student_count=0,
        )
    )


@router.put("/teachers/{teacher_id}", response_model=DataResponse[TeacherRead])
@limiter.limit("100/minute")
async def update_teacher(
    request: Request,
    teacher_id: uuid.UUID,
    body: TeacherUpdate,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[TeacherRead]:
    teacher = await _get_teacher(teacher_id, dev.id, session)

    if body.name is not None:
        await ensure_login_name_available(
            session, body.name, exclude_user_id=teacher.id
        )
        teacher.name = normalize_login_name(body.name)
    if body.surname is not None:
        teacher.surname = body.surname
    if body.password is not None:
        teacher.password_hash = hash_password(body.password)
        teacher.auth_version += 1
    if body.is_active is not None:
        if body.is_active and not teacher.is_active:
            await ensure_login_name_available(
                session, teacher.name or "", exclude_user_id=teacher.id
            )
        teacher.is_active = body.is_active
        if not body.is_active:
            teacher.auth_version += 1
            teacher.fcm_token = None
            await session.execute(
                delete(UserFcmToken).where(UserFcmToken.user_id == teacher.id)
            )
            await session.execute(
                update(EnrollmentToken)
                .where(
                    EnrollmentToken.created_by == teacher.id,
                    EnrollmentToken.used_at.is_(None),
                )
                .values(expires_at=func.now())
            )

    if body.is_active is not None:
        lifecycle_event(
            session,
            dev,
            teacher.id,
            "teacher.enabled" if body.is_active else "teacher.disabled",
        )
    await commit_login_identity(session)
    await session.refresh(teacher)

    counts_result = await session.execute(
        select(func.count(User.id)).where(
            User.role == "student", User.created_by == teacher.id
        )
    )
    student_count: int = counts_result.scalar_one()

    logger.info("Dev updated teacher %s", teacher.id)
    return DataResponse(
        data=TeacherRead(
            id=teacher.id,
            name=teacher.name,
            surname=teacher.surname,
            is_active=teacher.is_active,
            created_at=teacher.created_at,
            student_count=student_count,
        )
    )


@router.delete(
    "/teachers/{teacher_id}",
    response_model=DataResponse[None],
    deprecated=True,
    summary="Disable teacher (legacy alias)",
)
@limiter.limit("100/minute")
async def delete_teacher(
    request: Request,
    teacher_id: uuid.UUID,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[None]:
    teacher = await _get_teacher(teacher_id, dev.id, session)
    teacher.is_active = False
    teacher.auth_version += 1
    teacher.fcm_token = None
    await session.execute(
        delete(UserFcmToken).where(UserFcmToken.user_id == teacher.id)
    )
    await session.execute(
        update(EnrollmentToken)
        .where(
            EnrollmentToken.created_by == teacher.id,
            EnrollmentToken.used_at.is_(None),
        )
        .values(expires_at=func.now())
    )
    lifecycle_event(session, dev, teacher.id, "teacher.disabled")
    await session.commit()
    logger.info("Dev disabled teacher account %s", teacher.id)
    return DataResponse(data=None)


@router.delete("/teachers/{teacher_id}/purge", response_model=DataResponse[dict])
@limiter.limit("20/minute")
async def purge_teacher(
    request: Request,
    teacher_id: uuid.UUID,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
    cascade_students: bool = False,
) -> DataResponse[dict]:
    """Permanently delete a disabled teacher, optionally including owned students."""
    return DataResponse(
        data=await purge_teacher_data(
            session,
            dev,
            teacher_id,
            cascade_students,
        )
    )


@router.get(
    "/teachers/{teacher_id}/activity", response_model=DataResponse[list[ActivityItem]]
)
@limiter.limit("100/minute")
async def get_teacher_activity(
    request: Request,
    teacher_id: uuid.UUID,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[ActivityItem]]:
    """Return the teacher's immutable state-changing API audit trail."""
    await _get_teacher(teacher_id, dev.id, session)

    result = await session.execute(
        select(AuditEvent)
        .where(
            AuditEvent.actor_id == str(teacher_id),
            or_(
                AuditEvent.action.like("teacher.http.%"),
                AuditEvent.action.like("teacher.vpn_restart.%"),
                AuditEvent.action.like("teacher.dns_retry.%"),
            ),
        )
        .order_by(AuditEvent.created_at.desc())
        .limit(200)
    )
    events = result.scalars().all()
    return DataResponse(data=[_activity_from_http(event) for event in events])
