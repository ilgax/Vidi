import logging
import uuid
from datetime import datetime
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel, ConfigDict
from sqlalchemy import func, select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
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
    type: str        # 'student_created' | 'token_issued' | 'block_added'
    description: str
    at: datetime


# ── Helpers ───────────────────────────────────────────────────────────────────

async def _get_teacher(teacher_id: uuid.UUID, dev_id: uuid.UUID, session: AsyncSession) -> User:
    result = await session.execute(
        select(User).where(
            User.id == teacher_id,
            User.role == "teacher",
            User.created_by == dev_id,
        )
    )
    teacher = result.scalar_one_or_none()
    if teacher is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Teacher not found")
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
        select(User)
        .where(User.role != "dev")
        .order_by(User.role, User.name)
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
    student_counts: dict[uuid.UUID, int] = {row[0]: row[1] for row in counts_result.all()}

    result = await session.execute(
        select(User)
        .where(User.role == "teacher", User.created_by == dev.id)
        .order_by(User.created_at)
    )
    teachers = result.scalars().all()

    return DataResponse(data=[
        TeacherRead(
            id=t.id,
            name=t.name,
            surname=t.surname,
            is_active=t.is_active,
            created_at=t.created_at,
            student_count=student_counts.get(t.id, 0),
        )
        for t in teachers
    ])


@router.post("/teachers", response_model=DataResponse[TeacherRead], status_code=status.HTTP_201_CREATED)
@limiter.limit("100/minute")
async def create_teacher(
    request: Request,
    body: TeacherCreate,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[TeacherRead]:
    teacher = User(
        name=body.name,
        surname=body.surname,
        password_hash=hash_password(body.password),
        role="teacher",
        created_by=dev.id,
    )
    session.add(teacher)
    await session.commit()
    await session.refresh(teacher)
    logger.info("Dev created teacher %s", teacher.id)
    return DataResponse(data=TeacherRead(
        id=teacher.id,
        name=teacher.name,
        surname=teacher.surname,
        is_active=teacher.is_active,
        created_at=teacher.created_at,
        student_count=0,
    ))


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
        teacher.name = body.name
    if body.surname is not None:
        teacher.surname = body.surname
    if body.password is not None:
        teacher.password_hash = hash_password(body.password)
    if body.is_active is not None:
        teacher.is_active = body.is_active

    await session.commit()
    await session.refresh(teacher)

    counts_result = await session.execute(
        select(func.count(User.id))
        .where(User.role == "student", User.created_by == teacher.id)
    )
    student_count: int = counts_result.scalar_one()

    logger.info("Dev updated teacher %s", teacher.id)
    return DataResponse(data=TeacherRead(
        id=teacher.id,
        name=teacher.name,
        surname=teacher.surname,
        is_active=teacher.is_active,
        created_at=teacher.created_at,
        student_count=student_count,
    ))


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
    await session.commit()
    logger.info("Dev deactivated teacher %s", teacher.id)
    return DataResponse(data=None)


@router.get("/teachers/{teacher_id}/activity", response_model=DataResponse[list[ActivityItem]])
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
        events.append(ActivityItem(
            type="student_created",
            description=f"Created student {display}",
            at=created_at,
        ))

    # Enrollment tokens issued — use expires_at as the issue timestamp
    # (tokens expire 15 minutes after creation; expires_at is the only stored time)
    tokens_result = await session.execute(
        select(EnrollmentToken.expires_at, User.name, User.surname)
        .join(User, User.id == EnrollmentToken.student_id)
        .where(EnrollmentToken.created_by == teacher_id)
        .order_by(EnrollmentToken.expires_at.desc())
        .limit(200)
    )
    for created_at, name, surname in tokens_result.all():
        display = " ".join(p for p in [name, surname] if p) or "(unnamed)"
        events.append(ActivityItem(
            type="token_issued",
            description=f"Issued enrollment token for {display}",
            at=created_at,
        ))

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
        events.append(ActivityItem(
            type="block_added",
            description=desc,
            at=created_at,
        ))

    events.sort(key=lambda e: e.at, reverse=True)
    return DataResponse(data=events[:200])


class TestAlertResponse(BaseModel):
    score: int
    alert_fired: bool
    device_id: str
    teacher_id: str | None
    teacher_has_fcm_token: bool
    fcm_configured: bool


@router.post("/fire-test-alert", response_model=DataResponse[TestAlertResponse])
@limiter.limit("10/minute")
async def fire_test_alert(
    request: Request,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[TestAlertResponse]:
    """
    Dev-only: trigger score_checkin with a foreign residential IP on the first
    available device. Returns diagnostics so you can see exactly where the FCM
    pipeline is or isn't working.
    """
    from app.config import settings as _settings
    from app.services.alert_service import score_checkin
    from app.services.ip_intelligence import IPInfo

    # Pick a device whose student was created by the dev account so the
    # FCM push goes to the right teacher (dev itself).
    device_result = await session.execute(
        select(Device).join(User, User.id == Device.student_id)
        .where(User.created_by == dev.id)
        .limit(1)
    )
    device = device_result.scalar_one_or_none()
    if device is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND,
            detail="No devices found for students created by this dev account",
        )

    # Look up teacher and FCM token before scoring so we can report on them
    teacher_row = await session.execute(
        select(User.id, User.fcm_token).where(User.id == (
            select(User.created_by).where(User.id == device.student_id).scalar_subquery()
        ))
    )
    teacher = teacher_row.one_or_none()
    teacher_id = str(teacher[0]) if teacher else None
    teacher_has_fcm_token = bool(teacher[1]) if teacher else False

    fake_ip_info = IPInfo(
        ip="1.2.3.4",
        country="US",
        asn="AS12345",
        ip_type="residential",
        is_vpn=False,
        is_tor=False,
        is_datacenter=False,
    )
    score = await score_checkin(session, device, fake_ip_info)
    await session.commit()

    logger.info(
        "Dev fired test alert: device=%s score=%d teacher=%s has_fcm_token=%s",
        device.id, score, teacher_id, teacher_has_fcm_token,
    )
    return DataResponse(data=TestAlertResponse(
        score=score,
        alert_fired=score >= 4,
        device_id=str(device.id),
        teacher_id=teacher_id,
        teacher_has_fcm_token=teacher_has_fcm_token,
        fcm_configured=bool(_settings.FCM_CREDENTIALS_JSON),
    ))
