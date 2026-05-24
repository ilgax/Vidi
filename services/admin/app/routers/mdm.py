import hashlib
import hmac
import logging
from datetime import datetime, timezone
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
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
    """Manual enrollment endpoint.

    Legacy — iOS enrollment is now handled automatically by NanoMDM via the
    MDM payload in the .mobileconfig profile.  This endpoint is retained for
    Android v2 (and any platform that cannot use the Apple MDM protocol).
    """
    result = await session.execute(
        select(EnrollmentToken).where(EnrollmentToken.token == payload.token)
    )
    enrollment = result.scalar_one_or_none()

    if enrollment is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Invalid enrollment token"
        )

    now = datetime.now(timezone.utc)

    if enrollment.used_at is not None:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="Enrollment token has already been used",
        )

    if enrollment.expires_at < now:
        raise HTTPException(
            status_code=status.HTTP_410_GONE, detail="Enrollment token has expired"
        )

    result = await session.execute(select(Device).where(Device.udid == payload.udid))
    if result.scalar_one_or_none() is not None:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="Device with this UDID is already enrolled",
        )

    device_kwargs: dict = dict(
        student_id=enrollment.student_id,
        udid=payload.udid,
        platform=payload.platform,
        name=payload.name,
        model=payload.model,
        os_version=payload.os_version,
        push_token=payload.push_token,
    )
    if enrollment.pre_device_id is not None:
        device_kwargs["id"] = enrollment.pre_device_id

    device = Device(**device_kwargs)
    session.add(device)
    await session.flush()

    enrollment.used_at = now
    enrollment.device_id = device.id

    await session.commit()
    await session.refresh(device)

    logger.info(
        "Device enrolled (legacy): udid=%s student=%s", device.udid, device.student_id
    )

    # Build signed v1 token — the device stores this opaque string as its identity.
    device_uuid = str(device.id)
    msg = f"v1.{device_uuid}".encode()
    sig = hmac.new(settings.SECRET_KEY.encode(), msg, hashlib.sha256).hexdigest()
    signed_token = f"v1.{device_uuid}.{sig}"

    device_data = DeviceRead.model_validate(device)
    return DataResponse(data=device_data.model_copy(update={"id": signed_token}))
