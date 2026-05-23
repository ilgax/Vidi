import logging
import uuid
from datetime import datetime, timedelta, timezone
from typing import Annotated

from fastapi import APIRouter, Depends, Request
from sqlalchemy import delete as sa_delete, select, update as sa_update
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.alert import Alert
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_device
from app.schemas import DataResponse
from app.schemas.device import DeviceRead, DeviceUpdate, DeviceLockRequest

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher-devices"])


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

    async with session.begin():
        await session.execute(sa_delete(Alert).where(Alert.device_id == device_id))
        await session.execute(sa_delete(DnsLog).where(DnsLog.device_id == device_id))
        await session.execute(
            sa_update(EnrollmentToken)
            .where(EnrollmentToken.device_id == device_id)
            .values(device_id=None)
        )
        await session.delete(device)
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
        device.locked_until = datetime(9999, 12, 31, tzinfo=timezone.utc)

    await session.commit()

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
