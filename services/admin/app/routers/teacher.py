import logging
import secrets
import uuid
from datetime import datetime, timedelta, timezone
from typing import Annotated, Optional

from fastapi import APIRouter, Depends, HTTPException, Query, Request, status
from sqlalchemy import delete as sa_delete, func, select, update as sa_update
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import (
    assert_device_owned_by_teacher,
    assert_student_owned_by_teacher,
    require_teacher,
)
from app.core.security import hash_password
from app.config import settings
from app.database import get_session
from app.models.alert import Alert
from app.models.block_rule import BlockRule
from app.models.device import Device
from app.models.schedule import Schedule
from app.models.dns_log import DnsLog
from app.models.enrollment_token import EnrollmentToken
from app.models.system_setting import SystemSetting
from app.models.user import User
from app.services.fcm import send_silent_push
from app.schemas import DataResponse
from app.schemas.alert import AlertRead, AlertUpdate
from app.schemas.block_rule import BlockRuleCreate, BlockRuleRead
from app.schemas.schedule import ScheduleCreate, ScheduleRead, ScheduleUpdate
from app.schemas.device import DeviceRead, DeviceUpdate, DeviceLockRequest
from app.schemas.dns_log import DNSLogPage, DNSLogRead, DNSStats, DomainStat
from app.schemas.token import EnrollmentTokenRead, TokenCreate
from app.schemas.user import UserCreate, UserRead, UserUpdate
from app.services.storage import upload_lock_image
from fastapi import UploadFile, File

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher"])


# ── Private helpers ───────────────────────────────────────────────────────────


async def _get_owned_student(
    student_id: uuid.UUID,
    teacher: User,
    session: AsyncSession,
) -> User:
    result = await session.execute(
        select(User).where(
            User.id == student_id, User.role == "student", User.is_active
        )
    )
    student = result.scalar_one_or_none()
    if student is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Student not found"
        )
    assert_student_owned_by_teacher(student, teacher)
    return student


async def _get_owned_device(
    device_id: uuid.UUID,
    teacher: User,
    session: AsyncSession,
) -> Device:
    result = await session.execute(select(Device).where(Device.id == device_id))
    device = result.scalar_one_or_none()
    if device is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Device not found"
        )
    await assert_device_owned_by_teacher(device, teacher, session)
    return device


async def _get_owned_schedule(
    schedule_id: uuid.UUID,
    teacher: User,
    session: AsyncSession,
) -> Schedule:
    result = await session.execute(select(Schedule).where(Schedule.id == schedule_id))
    schedule = result.scalar_one_or_none()
    if schedule is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Schedule not found"
        )
    owner = (
        await session.execute(select(User).where(User.id == schedule.student_id))
    ).scalar_one_or_none()
    if owner is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Student not found"
        )
    assert_student_owned_by_teacher(owner, teacher)
    return schedule


# ── Students ──────────────────────────────────────────────────────────────────


@router.get("/students", response_model=DataResponse[list[UserRead]])
@limiter.limit("100/minute")
async def list_students(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[UserRead]]:
    query = select(User).where(User.role == "student", User.is_active == True)  # noqa: E712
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
    student = await _get_owned_student(student_id, teacher, session)

    if body.name is not None:
        student.name = body.name
    if body.surname is not None:
        student.surname = body.surname
    if body.is_active is not None:
        student.is_active = body.is_active

    await session.commit()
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
    student.is_active = False
    await session.commit()

    logger.info("Teacher %s soft-deleted student %s", teacher.id, student.id)
    return DataResponse(data={})


# ── Tokens ────────────────────────────────────────────────────────────────────


@router.post(
    "/tokens",
    response_model=DataResponse[EnrollmentTokenRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_token(
    request: Request,
    body: TokenCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[EnrollmentTokenRead]:
    await _get_owned_student(body.student_id, teacher, session)

    token = EnrollmentToken(
        token=secrets.token_urlsafe(6),
        student_id=body.student_id,
        created_by=teacher.id,
        created_at=datetime.now(timezone.utc),
        expires_at=datetime.now(timezone.utc)
        + timedelta(minutes=body.expires_in_minutes),
    )
    session.add(token)
    await session.commit()
    await session.refresh(token)

    logger.info(
        "Teacher %s created enrollment token for student %s",
        teacher.id,
        body.student_id,
    )
    await audit(
        session,
        actor=teacher,
        action="token.created",
        target_type="enrollment_token",
        target_id=str(token.id),
        details={"student_id": str(body.student_id)},
    )
    return DataResponse(data=EnrollmentTokenRead.model_validate(token))


@router.get("/tokens", response_model=DataResponse[list[EnrollmentTokenRead]])
@limiter.limit("100/minute")
async def list_tokens(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[EnrollmentTokenRead]]:
    # Join through student to enforce teacher ownership
    query = select(EnrollmentToken).join(User, User.id == EnrollmentToken.student_id)
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)

    result = await session.execute(query)
    tokens = result.scalars().all()
    return DataResponse(data=[EnrollmentTokenRead.model_validate(t) for t in tokens])


@router.delete("/tokens/{token_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_token(
    request: Request,
    token_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    result = await session.execute(
        select(EnrollmentToken).where(EnrollmentToken.id == token_id)
    )
    enrollment = result.scalar_one_or_none()
    if enrollment is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Token not found"
        )

    # Verify the token belongs to one of this teacher's students.
    # Do not filter by is_active — tokens for soft-deleted students must still be deletable.
    result_user = await session.execute(
        select(User).where(User.id == enrollment.student_id, User.role == "student")
    )
    student = result_user.scalar_one_or_none()
    if student is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Token not found"
        )
    assert_student_owned_by_teacher(student, teacher)

    await session.delete(enrollment)
    await session.commit()

    logger.info("Teacher %s deleted enrollment token %s", teacher.id, token_id)
    return DataResponse(data={})


# ── Devices ───────────────────────────────────────────────────────────────────


@router.get("/devices", response_model=DataResponse[list[DeviceRead]])
@limiter.limit("100/minute")
async def list_devices(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[DeviceRead]]:
    query = select(Device).join(User, User.id == Device.student_id)
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    result = await session.execute(query)
    devices = result.scalars().all()
    return DataResponse(data=[DeviceRead.model_validate(d) for d in devices])


@router.get("/devices/{device_id}", response_model=DataResponse[DeviceRead])
@limiter.limit("100/minute")
async def get_device(
    request: Request,
    device_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[DeviceRead]:
    device = await _get_owned_device(device_id, teacher, session)
    return DataResponse(data=DeviceRead.model_validate(device))


@router.put("/devices/{device_id}", response_model=DataResponse[DeviceRead])
@limiter.limit("100/minute")
async def update_device(
    request: Request,
    device_id: uuid.UUID,
    body: DeviceUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[DeviceRead]:
    device = await _get_owned_device(device_id, teacher, session)

    if body.name is not None:
        device.name = body.name
    if body.grace_period_mins is not None:
        device.grace_period_mins = body.grace_period_mins
    if body.status is not None:
        device.status = body.status

    await session.commit()
    await session.refresh(device)
    return DataResponse(data=DeviceRead.model_validate(device))


@router.delete("/devices/{device_id}", response_model=DataResponse[dict])
@limiter.limit("10/minute")
async def delete_device(
    request: Request,
    device_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    device = await _get_owned_device(device_id, teacher, session)

    await session.execute(sa_delete(Alert).where(Alert.device_id == device_id))
    await session.execute(sa_delete(DnsLog).where(DnsLog.device_id == device_id))
    await session.execute(
        sa_update(EnrollmentToken)
        .where(EnrollmentToken.device_id == device_id)
        .values(device_id=None)
    )

    await session.delete(device)
    await session.commit()
    logger.info("Device deleted: id=%s student_id=%s", device.id, device.student_id)
    return DataResponse(data={"deleted": str(device_id)})


@router.post("/devices/{device_id}/lock", response_model=DataResponse[DeviceRead])
@limiter.limit("20/minute")
async def lock_device(
    request: Request,
    device_id: uuid.UUID,
    body: DeviceLockRequest,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[DeviceRead]:
    import httpx

    device = await _get_owned_device(device_id, teacher, session)

    if body.duration_mins:
        device.locked_until = datetime.now(timezone.utc) + timedelta(
            minutes=body.duration_mins
        )
    else:
        # Indefinite lock (set to very far future)
        device.locked_until = datetime(9999, 12, 31, tzinfo=timezone.utc)

    await session.commit()

    # Send FCM for Android
    if device.platform == "android" and device.push_token:
        try:
            await send_silent_push(
                device.push_token,
                {
                    "action": "lock",
                    "until": device.locked_until.isoformat()
                    if device.locked_until
                    else "none",
                    "message": body.message or "",
                    "image_url": body.image_url or "",
                },
            )
        except Exception:
            logger.exception("Failed to send FCM lock to Android device %s", device_id)

    # Trigger action in Go Core (mainly for iOS MDM)
    try:
        async with httpx.AsyncClient(timeout=10.0) as client:
            await client.post(
                f"{settings.CORE_API_URL}/internal/device/{device_id}/lock",
                json={
                    "locked_until": device.locked_until.isoformat()
                    if device.locked_until
                    else None
                },
            )
    except Exception:
        logger.exception("Failed to notify core service of device lock")

    await audit(
        session,
        actor=teacher,
        action="device_lock",
        details={"device_id": str(device_id), "duration": body.duration_mins},
    )
    return DataResponse(data=DeviceRead.model_validate(device))


@router.post("/devices/{device_id}/unlock", response_model=DataResponse[DeviceRead])
@limiter.limit("20/minute")
async def unlock_device(
    request: Request,
    device_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[DeviceRead]:
    import httpx

    device = await _get_owned_device(device_id, teacher, session)
    device.locked_until = None
    await session.commit()

    # Send FCM for Android
    if device.platform == "android" and device.push_token:
        try:
            await send_silent_push(device.push_token, {"action": "unlock"})
        except Exception:
            logger.exception(
                "Failed to send FCM unlock to Android device %s", device_id
            )

    # Trigger action in Go Core
    try:
        async with httpx.AsyncClient(timeout=10.0) as client:
            await client.post(
                f"{settings.CORE_API_URL}/internal/device/{device_id}/unlock"
            )
    except Exception:
        logger.exception("Failed to notify core service of device unlock")

    await audit(
        session,
        actor=teacher,
        action="device_unlock",
        details={"device_id": str(device_id)},
    )
    return DataResponse(data=DeviceRead.model_validate(device))


# ── DNS logs ──────────────────────────────────────────────────────────────────


@router.get("/dns-logs", response_model=DataResponse[DNSLogPage])
@limiter.limit("100/minute")
async def list_dns_logs(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: Annotated[Optional[uuid.UUID], Query()] = None,
    domain: Annotated[Optional[str], Query()] = None,
    since: Annotated[Optional[datetime], Query()] = None,
    until: Annotated[Optional[datetime], Query()] = None,
    limit: Annotated[int, Query(ge=1, le=500)] = 100,
    before: Annotated[Optional[int], Query()] = None,
) -> DataResponse[DNSLogPage]:
    # Cursor-based pagination: scan backwards through bigserial id (newest first)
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
    if domain is not None:
        query = query.where(DnsLog.domain.ilike(f"%{domain}%"))
    if since is not None:
        query = query.where(DnsLog.queried_at >= since)
    if until is not None:
        query = query.where(DnsLog.queried_at <= until)

    query = query.limit(limit)

    result = await session.execute(query)
    logs = result.scalars().all()

    # Provide the next cursor only when a full page was returned — indicates more rows exist
    next_cursor = logs[-1].id if len(logs) == limit else None
    return DataResponse(
        data=DNSLogPage(
            items=[DNSLogRead.model_validate(log_item) for log_item in logs],
            next_cursor=next_cursor,
        )
    )


@router.get("/dns-stats", response_model=DataResponse[DNSStats])
@limiter.limit("100/minute")
async def get_dns_stats(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    device_id: Annotated[Optional[uuid.UUID], Query()] = None,
    since: Annotated[Optional[datetime], Query()] = None,
    until: Annotated[Optional[datetime], Query()] = None,
    top_n: Annotated[int, Query(ge=1, le=50)] = 10,
) -> DataResponse[DNSStats]:
    # Base filter joining through device → student to enforce teacher ownership
    def _apply_filters(q):  # type: ignore[no-untyped-def]
        q = q.join(Device, Device.id == DnsLog.device_id).join(
            User, User.id == Device.student_id
        )
        if teacher.role != "dev":
            q = q.where(User.created_by == teacher.id)
        if device_id is not None:
            q = q.where(DnsLog.device_id == device_id)
        if since is not None:
            q = q.where(DnsLog.queried_at >= since)
        if until is not None:
            q = q.where(DnsLog.queried_at <= until)
        return q

    # Total + blocked counts
    counts_q = _apply_filters(
        select(
            func.count().label("total"),
            func.count().filter(DnsLog.blocked.is_(True)).label("blocked"),
        )
    )
    counts_row = (await session.execute(counts_q)).one()
    total: int = counts_row.total
    blocked: int = counts_row.blocked

    # Top N domains by query count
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
        data=DNSStats(total=total, blocked=blocked, top_domains=top_domains)
    )


# ── Alerts ────────────────────────────────────────────────────────────────────


@router.get("/alerts", response_model=DataResponse[list[AlertRead]])
@limiter.limit("100/minute")
async def list_alerts(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[AlertRead]]:
    query = (
        select(Alert)
        .join(Device, Device.id == Alert.device_id)
        .join(User, User.id == Device.student_id)
        .where(Alert.resolved_at.is_(None))
        .order_by(Alert.triggered_at.desc())
    )
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)

    result = await session.execute(query)
    alerts = result.scalars().all()
    return DataResponse(data=[AlertRead.model_validate(a) for a in alerts])


@router.put("/alerts/{alert_id}", response_model=DataResponse[AlertRead])
@limiter.limit("100/minute")
async def update_alert(
    request: Request,
    alert_id: uuid.UUID,
    body: AlertUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[AlertRead]:
    result = await session.execute(select(Alert).where(Alert.id == alert_id))
    alert = result.scalar_one_or_none()
    if alert is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Alert not found"
        )

    await _get_owned_device(alert.device_id, teacher, session)

    if body.acknowledged is not None:
        alert.acknowledged = body.acknowledged
    if body.resolved_at is not None:
        alert.resolved_at = body.resolved_at

    await session.commit()
    await session.refresh(alert)
    return DataResponse(data=AlertRead.model_validate(alert))


# ── Block rules ───────────────────────────────────────────────────────────────


@router.get("/blocks", response_model=DataResponse[list[BlockRuleRead]])
@limiter.limit("100/minute")
async def list_blocks(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[BlockRuleRead]]:
    query = select(BlockRule).where(BlockRule.active == True)  # noqa: E712
    if teacher.role != "dev":
        query = query.where(BlockRule.created_by == teacher.id)
    result = await session.execute(query)
    rules = result.scalars().all()
    return DataResponse(data=[BlockRuleRead.model_validate(r) for r in rules])


@router.post(
    "/blocks",
    response_model=DataResponse[BlockRuleRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_block(
    request: Request,
    body: BlockRuleCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[BlockRuleRead]:
    # If scoped to a specific student, verify ownership
    if body.student_id is not None:
        await _get_owned_student(body.student_id, teacher, session)

    rule = BlockRule(
        domain=body.domain,
        student_id=body.student_id,
        created_by=teacher.id,
    )
    session.add(rule)
    await session.commit()
    await session.refresh(rule)

    logger.info("Teacher %s created block rule for domain %s", teacher.id, body.domain)
    return DataResponse(data=BlockRuleRead.model_validate(rule))


@router.delete("/blocks/{block_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_block(
    request: Request,
    block_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    result = await session.execute(select(BlockRule).where(BlockRule.id == block_id))
    rule = result.scalar_one_or_none()
    if rule is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Block rule not found"
        )

    if teacher.role != "dev" and rule.created_by != teacher.id:
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN, detail="Access denied"
        )

    await session.delete(rule)
    await session.commit()

    logger.info("Teacher %s deleted block rule %s", teacher.id, block_id)
    return DataResponse(data={})


# ── Schedules ─────────────────────────────────────────────────────────────────


@router.get("/schedules", response_model=DataResponse[list[ScheduleRead]])
@limiter.limit("100/minute")
async def list_schedules(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[ScheduleRead]]:
    query = select(Schedule).join(User, User.id == Schedule.student_id)
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    result = await session.execute(query)
    schedules = result.scalars().all()
    return DataResponse(data=[ScheduleRead.model_validate(s) for s in schedules])


@router.post(
    "/schedules",
    response_model=DataResponse[ScheduleRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_schedule(
    request: Request,
    body: ScheduleCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[ScheduleRead]:
    await _get_owned_student(body.student_id, teacher, session)

    schedule = Schedule(
        student_id=body.student_id,
        days_of_week=body.days_of_week,
        start_time=body.start_time,
        end_time=body.end_time,
        timezone=body.timezone,
    )
    session.add(schedule)
    await session.commit()
    await session.refresh(schedule)

    logger.info(
        "Teacher %s created schedule for student %s", teacher.id, body.student_id
    )
    return DataResponse(data=ScheduleRead.model_validate(schedule))


@router.put("/schedules/{schedule_id}", response_model=DataResponse[ScheduleRead])
@limiter.limit("100/minute")
async def update_schedule(
    request: Request,
    schedule_id: uuid.UUID,
    body: ScheduleUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[ScheduleRead]:
    schedule = await _get_owned_schedule(schedule_id, teacher, session)

    if body.days_of_week is not None:
        schedule.days_of_week = body.days_of_week
    if body.start_time is not None:
        schedule.start_time = body.start_time
    if body.end_time is not None:
        schedule.end_time = body.end_time
    if body.timezone is not None:
        schedule.timezone = body.timezone

    await session.commit()
    await session.refresh(schedule)
    return DataResponse(data=ScheduleRead.model_validate(schedule))


@router.delete("/schedules/{schedule_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_schedule(
    request: Request,
    schedule_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    schedule = await _get_owned_schedule(schedule_id, teacher, session)
    await session.delete(schedule)
    await session.commit()

    logger.info("Teacher %s deleted schedule %s", teacher.id, schedule_id)
    return DataResponse(data={})


# ── System Settings ───────────────────────────────────────────────────────────


@router.get("/maintenance", response_model=DataResponse[bool])
async def get_maintenance_mode(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[bool]:
    result = await session.execute(
        select(SystemSetting).where(SystemSetting.key == "maintenance_mode")
    )
    setting = result.scalar_one_or_none()
    is_on = bool(setting.value == "true") if setting is not None else False
    return DataResponse(data=is_on)


@router.post("/maintenance", response_model=DataResponse[bool])
async def set_maintenance_mode(
    request: Request,
    is_on: bool,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[bool]:
    result = await session.execute(
        select(SystemSetting).where(SystemSetting.key == "maintenance_mode")
    )
    setting = result.scalar_one_or_none()
    if setting is None:
        setting = SystemSetting(key="maintenance_mode", value="false")
        session.add(setting)

    setting.value = "true" if is_on else "false"  # type: ignore[assignment]
    await session.commit()

    await audit(
        session,
        actor=teacher,
        action="maintenance_mode_toggle",
        details={"is_on": is_on},
    )
    logger.info("Teacher %s set maintenance mode to %s", teacher.id, is_on)
    return DataResponse(data=is_on)


@router.post("/lock-image", response_model=DataResponse[str])
@limiter.limit("5/minute")
async def upload_device_lock_image(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    file: UploadFile = File(...),
) -> DataResponse[str]:
    # 1. Basic validation
    if not file.content_type or not file.content_type.startswith("image/"):
        raise HTTPException(status_code=400, detail="File must be an image")

    # 2. Upload to R2
    url = await upload_lock_image(file.file, file.filename or "lock.png")
    if not url:
        raise HTTPException(status_code=500, detail="Failed to upload image")

    return DataResponse(data=url)
