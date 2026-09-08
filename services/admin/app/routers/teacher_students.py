import logging
import secrets
import uuid
from typing import Annotated

import httpx
from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import delete, exists, func, literal, select, text, update
from sqlalchemy.dialects.postgresql import insert as pg_insert
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import require_dev, require_teacher
from app.core.security import hash_password
from app.database import get_session
from app.models.alert import Alert
from app.models.app_block import AppBlockRule
from app.models.block_rule import BlockRule
from app.models.category_policy import CategoryPolicy
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.passkey_credential import PasskeyCredential
from app.models.schedule import Schedule
from app.models.screen_time import ScreenTimeRequest
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_student
from app.schemas import DataResponse
from app.schemas.user import UserCreate, UserRead, UserUpdate

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher-students"])


async def _invalidate_core_device_cache(device_id: uuid.UUID) -> None:
    """Evict Core's process-local device identity before deleting the row."""
    if not settings.INTERNAL_API_KEY:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="Core device cleanup is not configured",
        )
    try:
        async with httpx.AsyncClient(timeout=3.0) as client:
            response = await client.post(
                f"{settings.CORE_API_URL}/internal/device/{device_id}/invalidate-cache",
                headers={"X-Internal-Key": settings.INTERNAL_API_KEY},
            )
            response.raise_for_status()
    except httpx.HTTPError as exc:
        logger.error("Core cache invalidation failed for device %s: %s", device_id, exc)
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="Core device cleanup is temporarily unavailable",
        ) from exc


async def _mark_student_devices_removed(
    session: AsyncSession, student_id: uuid.UUID
) -> None:
    """Apply the explicit-removal alert invariant to all student devices."""
    await session.execute(
        text("SELECT pg_advisory_xact_lock(hashtextextended(:student_id, 0))"),
        {"student_id": str(student_id)},
    )
    # Lock the device rows before changing enrollment state or creating the terminal
    # alert. Core's single-device removal transition takes the same row lock,
    # so a concurrent teacher/MDM removal cannot create a second unresolved
    # removed alert for one device.
    locked_devices = await session.execute(
        select(Device.id).where(Device.student_id == student_id).with_for_update()
    )
    for device_id in locked_devices.scalars().all():
        await _invalidate_core_device_cache(device_id)
    # removed_at is canonical. Keep the legacy terminal value only as a
    # rollback mirror for an older binary; current readers ignore it.
    await session.execute(
        update(Device)
        .where(Device.student_id == student_id)
        .values(
            removed_at=func.coalesce(Device.removed_at, func.now()),
            status="removed",
        )
    )
    # Enrollment capabilities belong to the student lifecycle. Expire every
    # still-unused token in the same transaction as device deactivation so a
    # deactivated student cannot be enrolled through a stale Android or iOS
    # link.
    await session.execute(
        update(EnrollmentToken)
        .where(
            EnrollmentToken.student_id == student_id,
            EnrollmentToken.used_at.is_(None),
        )
        .values(expires_at=func.now())
    )
    await session.execute(
        update(Alert)
        .where(
            Alert.device_id.in_(
                select(Device.id).where(Device.student_id == student_id)
            ),
            Alert.resolved_at.is_(None),
            Alert.type.in_(
                (
                    "silent",
                    "protection_degraded",
                    "offline",
                    "vpn_suspected",
                    "android_user_switch",
                )
            ),
        )
        .values(resolved_at=func.now())
    )
    device_alerts = (
        # Rolling compatibility only: Core's incident_control cutover installs
        # a database fence that makes legacy INSERT/UPDATE statements no-ops.
        # The incident worker observes the canonical removed_at state instead.
        select(
            func.gen_random_uuid(),
            Device.id,
            literal("removed"),
            literal(4),
            func.now(),
            literal(False),
        )
        .where(Device.student_id == student_id)
        .where(
            ~exists().where(
                Alert.device_id == Device.id,
                Alert.type == "removed",
                Alert.resolved_at.is_(None),
            )
        )
    )
    await session.execute(
        pg_insert(Alert).from_select(
            ["id", "device_id", "type", "score", "triggered_at", "acknowledged"],
            device_alerts,
        )
    )
    # Converge any historical duplicate unresolved removal alerts while the
    # device rows are locked. This is bounded runtime cleanup, not a global
    # data migration, and retains the oldest alert as the canonical record.
    await session.execute(
        text(
            """
            WITH ranked AS (
                SELECT a.id,
                       row_number() OVER (
                           PARTITION BY a.device_id ORDER BY a.triggered_at, a.id
                       ) AS position
                FROM alerts a
                JOIN devices d ON d.id = a.device_id
                WHERE d.student_id = :student_id
                  AND a.type = 'removed'
                  AND a.resolved_at IS NULL
            )
            UPDATE alerts a
            SET resolved_at = now()
            FROM ranked r
            WHERE a.id = r.id AND r.position > 1
            """
        ),
        {"student_id": str(student_id)},
    )


@router.get("/students", response_model=DataResponse[list[UserRead]])
@limiter.limit("100/minute")
async def list_students(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[UserRead]]:
    query = select(User).where(User.role == "student", User.is_active == True)
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    result = await session.execute(query)
    students = result.scalars().all()
    return DataResponse(data=[UserRead.model_validate(s) for s in students])


@router.post(
    "/students",
    response_model=DataResponse[UserRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_student(
    request: Request,
    body: UserCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[UserRead]:
    if body.role != "student":
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="Teachers can only create student accounts",
        )

    password = body.password or secrets.token_urlsafe(24)
    student = User(
        name=body.name,
        surname=body.surname,
        password_hash=hash_password(password),
        role="student",
        created_by=teacher.id,
    )
    session.add(student)
    await session.commit()
    await session.refresh(student)
    logger.info("Teacher %s created student %s", teacher.id, student.id)
    return DataResponse(data=UserRead.model_validate(student))


@router.get("/students/{student_id}", response_model=DataResponse[UserRead])
@limiter.limit("100/minute")
async def get_student(
    request: Request,
    student_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[UserRead]:
    student = await _get_owned_student(student_id, teacher, session)
    return DataResponse(data=UserRead.model_validate(student))


@router.put("/students/{student_id}", response_model=DataResponse[UserRead])
@limiter.limit("100/minute")
async def update_student(
    request: Request,
    student_id: uuid.UUID,
    body: UserUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[UserRead]:
    # The update route is also the controlled reactivation path. Ownership and
    # the student role are still enforced by the helper; inactive students are
    # not exposed by list/get routes and cannot consume enrollment tokens until
    # they are explicitly active again.
    student = await _get_owned_student(
        student_id, teacher, session, include_inactive=True
    )
    if body.name is not None:
        student.name = body.name
    if body.surname is not None:
        student.surname = body.surname
    try:
        if body.is_active is not None:
            student.is_active = body.is_active
            if not body.is_active:
                await _mark_student_devices_removed(session, student_id)
        await session.commit()
    except Exception:
        await session.rollback()
        raise
    await session.refresh(student)
    return DataResponse(data=UserRead.model_validate(student))


@router.delete("/students/{student_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_student(
    request: Request,
    student_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    student = await _get_owned_student(student_id, teacher, session)
    try:
        student.is_active = False
        await _mark_student_devices_removed(session, student_id)
        await session.commit()
    except Exception:
        await session.rollback()
        raise
    logger.info("Teacher %s soft-deleted student %s", teacher.id, student.id)
    return DataResponse(data={})


@router.delete(
    "/students/{student_id}/purge",
    response_model=DataResponse[dict],
)
@limiter.limit("20/minute")
async def purge_student(
    request: Request,
    student_id: uuid.UUID,
    dev: Annotated[User, Depends(require_dev)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    result = await session.execute(
        select(User)
        .where(User.id == student_id, User.role == "student")
        .with_for_update()
    )
    student = result.scalar_one_or_none()
    if student is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Student not found"
        )
    if student.is_active:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="Disable the student before purging",
        )

    device_result = await session.execute(
        select(Device).where(Device.student_id == student_id).with_for_update()
    )
    devices = device_result.scalars().all()
    active_devices = [device for device in devices if device.removed_at is None]
    if active_devices:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="Student still has an enrolled device; remove it first",
        )

    try:
        for device in devices:
            await _invalidate_core_device_cache(device.id)
        device_ids = select(Device.id).where(Device.student_id == student_id)
        # Keep token rows auditable while removing every reference to devices
        # that are about to be deleted. Device-owned operational tables and
        # alert/DNS history are removed by their device FK cascades.
        await session.execute(
            update(EnrollmentToken)
            .where(EnrollmentToken.device_id.in_(device_ids))
            .values(device_id=None)
        )
        await session.execute(
            text(
                "DELETE FROM dns_log_receipts "
                "WHERE device_id IN "
                "(SELECT id FROM devices WHERE student_id = :student_id)"
            ),
            {"student_id": str(student_id)},
        )
        await session.execute(
            delete(ScreenTimeRequest).where(ScreenTimeRequest.requested_by == student_id)
        )
        await session.execute(delete(Device).where(Device.student_id == student_id))

        # Explicitly clear student-owned rows whose ownership is not reached
        # through a device cascade. These are all test/student data, while the
        # creator teacher remains untouched.
        await session.execute(delete(Schedule).where(Schedule.student_id == student_id))
        await session.execute(delete(BlockRule).where(BlockRule.student_id == student_id))
        await session.execute(
            delete(CategoryPolicy).where(CategoryPolicy.student_id == student_id)
        )
        await session.execute(
            delete(AppBlockRule).where(AppBlockRule.student_id == student_id)
        )
        await session.execute(
            delete(EnrollmentToken).where(EnrollmentToken.student_id == student_id)
        )
        await session.execute(
            delete(PasskeyCredential).where(PasskeyCredential.user_id == student_id)
        )
        await session.execute(delete(User).where(User.id == student_id))
        await session.commit()
    except Exception:
        await session.rollback()
        raise

    await audit(
        session,
        actor=dev,
        action="student_purge",
        target_type="user",
        target_id=str(student_id),
        details={"removed_device_count": len(devices)},
    )
    logger.warning("Dev %s permanently purged disabled student %s", dev.id, student_id)
    return DataResponse(data={"purged": str(student_id)})
