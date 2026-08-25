import logging
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated

import httpx
from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel, ConfigDict
from sqlalchemy import func, select, update
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.limiter import limiter
from app.core.login_identity import (
    commit_login_identity,
    ensure_login_name_available,
    normalize_login_name,
)
from app.core.permissions import require_dev
from app.core.security import hash_password
from app.database import get_session
from app.models.block_rule import BlockRule
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.schemas import DataResponse

logger = logging.getLogger(__name__)
router = APIRouter(prefix="/api/dev", tags=["dev"])


# ── Metrics schemas ────────────────────────────────────────────────────────


class DNSMetrics(BaseModel):
    cache_size: int = 0
    cache_hits: int = 0
    cache_misses: int = 0
    cache_stores: int = 0
    hit_pct: str = "0.0"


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


# ── Metrics endpoint ───────────────────────────────────────────────────────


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

    # Fetch DNS plugin metrics
    try:
        async with httpx.AsyncClient(timeout=3.0) as client:
            resp = await client.get(f"{upstream_url}/metrics")
            if resp.status_code == 200:
                data = resp.json()
                dns_metrics = DNSMetrics(
                    cache_size=data.get("cache_size", 0),
                    cache_hits=data.get("cache_hits", 0),
                    cache_misses=data.get("cache_misses", 0),
                    cache_stores=data.get("cache_stores", 0),
                    hit_pct=data.get("hit_pct", "0.0"),
                )
    except (httpx.HTTPError, ValueError) as exc:
        logger.warning("Failed to fetch DNS metrics: %s", exc)

    # Backend metrics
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

    from app.models.enrollment_token import EnrollmentToken

    logins_result = await session.execute(
        select(func.count())
        .select_from(EnrollmentToken)
        .where(EnrollmentToken.used_at >= last_24h)
    )
    recent_logins = logins_result.scalar_one()

    backend_metrics = BackendMetrics(
        total_devices=total_devices,
        active_devices=active_devices,
        total_students=total_students,
        total_teachers=total_teachers,
        open_alerts=open_alerts,
        recent_logins=recent_logins,
    )

    return DataResponse(
        data=MetricsResponse(
            dns=dns_metrics,
            backend=backend_metrics,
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


# ── Schemas ───────────────────────────────────────────────────────────────────


class TeacherCreate(BaseModel):
    name: str
    surname: str | None = None
    password: str


class TeacherUpdate(BaseModel):
    name: str | None = None
    surname: str | None = None
    password: str | None = None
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
    type: str  # 'student_created' | 'token_issued' | 'block_added'
    description: str
    at: datetime


# ── Helpers ───────────────────────────────────────────────────────────────────


async def _get_teacher(
    teacher_id: uuid.UUID, dev_id: uuid.UUID, session: AsyncSession
) -> User:
    result = await session.execute(
        select(User).where(
            User.id == teacher_id,
            User.role == "teacher",
            User.created_by == dev_id,
        )
    )
    teacher = result.scalar_one_or_none()
    if teacher is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Teacher not found"
        )
    return teacher


# ── Routes ────────────────────────────────────────────────────────────────────


@router.get("/users", response_model=DataResponse[list[UserSummary]])
@limiter.limit("100/minute")
async def list_users(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[UserSummary]]:
    """All non-dev users, for the impersonation picker."""
    result = await session.execute(
        select(User).where(User.role != "dev").order_by(User.role, User.name)
    )
    users = result.scalars().all()
    return DataResponse(data=[UserSummary.model_validate(u) for u in users])


@router.get("/teachers", response_model=DataResponse[list[TeacherRead]])
@limiter.limit("100/minute")
async def list_teachers(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[TeacherRead]]:
    # Count students per teacher in one query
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
            session,
            body.name,
            exclude_user_id=teacher.id,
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
                session,
                teacher.name or "",
                exclude_user_id=teacher.id,
            )
        teacher.is_active = body.is_active
        if not body.is_active:
            teacher.auth_version += 1
            await session.execute(
                update(EnrollmentToken)
                .where(
                    EnrollmentToken.created_by == teacher.id,
                    EnrollmentToken.used_at.is_(None),
                )
                .values(expires_at=func.now())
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


# noinspection PyTypeChecker
@router.delete("/teachers/{teacher_id}", response_model=DataResponse[None])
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
    # Users are soft-deleted in Vidi. Detaching the teacher from the creating
    # dev account removes it from teacher management while preserving all
    # historical foreign-key references (students, devices, blocks, audits).
    teacher.created_by = None
    await session.execute(
        update(EnrollmentToken)
        .where(
            EnrollmentToken.created_by == teacher.id,
            EnrollmentToken.used_at.is_(None),
        )
        .values(expires_at=func.now())
    )
    await session.commit()
    logger.info("Dev deleted teacher account %s", teacher.id)
    await audit(
        session,
        actor=dev,
        action="teacher.deleted",
        target_type="user",
        target_id=str(teacher.id),
        details={"students_preserved": True},
    )
    return DataResponse(data=None)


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
    await _get_teacher(teacher_id, dev.id, session)

    events: list[ActivityItem] = []

    # Students created
    students_result = await session.execute(
        select(User.name, User.surname, User.created_at)
        .where(User.role == "student", User.created_by == teacher_id)
        .order_by(User.created_at.desc())
        .limit(200)
    )
    for name, surname, created_at in students_result.all():
        display = " ".join(p for p in [name, surname] if p) or "(unnamed)"
        events.append(
            ActivityItem(
                type="student_created",
                description=f"Created student {display}",
                at=created_at,
            )
        )

    # Enrollment tokens issued — use created_at for the issue timestamp
    tokens_result = await session.execute(
        select(EnrollmentToken.created_at, User.name, User.surname)
        .join(User, User.id == EnrollmentToken.student_id)
        .where(EnrollmentToken.created_by == teacher_id)
        .order_by(EnrollmentToken.created_at.desc())
        .limit(200)
    )
    for issued_at, name, surname in tokens_result.all():
        display = " ".join(p for p in [name, surname] if p) or "(unnamed)"
        events.append(
            ActivityItem(
                type="token_issued",
                description=f"Issued enrollment token for {display}",
                at=issued_at,
            )
        )

    # Block rules added
    blocks_result = await session.execute(
        select(BlockRule.domain, BlockRule.created_at, User.name, User.surname)
        .outerjoin(User, User.id == BlockRule.student_id)
        .where(BlockRule.created_by == teacher_id)
        .order_by(BlockRule.created_at.desc())
        .limit(200)
    )
    for domain, created_at, name, surname in blocks_result.all():
        if name or surname:
            target = " ".join(p for p in [name, surname] if p)
            desc = f"Blocked {domain} for {target}"
        else:
            desc = f"Blocked {domain} globally"
        events.append(
            ActivityItem(
                type="block_added",
                description=desc,
                at=created_at,
            )
        )

    events.sort(key=lambda e: e.at, reverse=True)
    return DataResponse(data=events[:200])
