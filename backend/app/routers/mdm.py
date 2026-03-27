import logging
from datetime import datetime, timezone
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.database import get_session
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.schemas import DataResponse
from app.schemas.device import DeviceRead
from app.schemas.token import EnrollRequest

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/mdm", tags=["mdm"])


@router.post("/enroll", response_model=DataResponse[DeviceRead])
@limiter.limit("10/minute")
async def enroll(
    request: Request,
    payload: EnrollRequest,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[DeviceRead]:
    result = await session.execute(
        select(EnrollmentToken).where(EnrollmentToken.token == payload.token)
    )
    enrollment = result.scalar_one_or_none()

    if enrollment is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND,
            detail="Invalid enrollment token",
        )

    now = datetime.now(timezone.utc)

    if enrollment.used_at is not None:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="Enrollment token has already been used",
        )

    if enrollment.expires_at < now:
        raise HTTPException(
            status_code=status.HTTP_410_GONE,
            detail="Enrollment token has expired",
        )

    # Check the UDID isn't already enrolled
    result = await session.execute(
        select(Device).where(Device.udid == payload.udid)
    )
    if result.scalar_one_or_none() is not None:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="Device with this UDID is already enrolled",
        )

    device = Device(
        student_id=enrollment.student_id,
        udid=payload.udid,
        platform=payload.platform,
        name=payload.name,
        model=payload.model,
        os_version=payload.os_version,
    )
    session.add(device)
    await session.flush()  # assigns device.id before we reference it

    enrollment.used_at = now
    enrollment.device_id = device.id

    await session.commit()
    await session.refresh(device)

    logger.info(
        "Device enrolled: udid=%s student=%s", device.udid, device.student_id
    )
    return DataResponse(data=DeviceRead.model_validate(device))


@router.post("/checkin")
async def checkin(request: Request) -> dict:
    # TODO: auth method TBD — server authority vs device authority
    return {"commands": []}
