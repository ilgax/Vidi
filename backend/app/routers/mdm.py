import logging
import uuid
from datetime import datetime, timezone
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, Response, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.limiter import limiter
from app.database import get_session
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.device import DeviceRead
from app.schemas.token import EnrollRequest
from app.services.profile_generator import generate_profile

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/mdm", tags=["mdm"])


@router.get("/profile/{token}")
@limiter.limit("10/minute")
async def download_profile(
    request: Request,
    token: str,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> Response:
    """Return a .mobileconfig profile for the given enrollment token.

    No authentication required — the token itself is the credential.
    The link is shared by the teacher via a QR code or direct URL.

    On first request the endpoint assigns a ``pre_device_id`` UUID to the
    token.  This UUID is embedded in the profile's X-Device-ID header so that
    DNS logs are linkable to the device from the moment the profile installs,
    before MDM enrollment completes.
    """
    result = await session.execute(
        select(EnrollmentToken).where(EnrollmentToken.token == token)
    )
    enrollment = result.scalar_one_or_none()

    if enrollment is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Invalid enrollment token")

    now = datetime.now(timezone.utc)

    if enrollment.used_at is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="Enrollment token has already been used")

    if enrollment.expires_at < now:
        raise HTTPException(status_code=status.HTTP_410_GONE, detail="Enrollment token has expired")

    # Assign a stable pre_device_id on first download; subsequent downloads
    # for the same token return a profile with the same UUID.
    if enrollment.pre_device_id is None:
        enrollment.pre_device_id = uuid.uuid4()
        await session.commit()
        await session.refresh(enrollment)

    # Fetch student email for the profile display name.
    student_result = await session.execute(
        select(User.email).where(User.id == enrollment.student_id)
    )
    student_email: str = student_result.scalar_one_or_none() or "Unknown"

    profile_bytes = generate_profile(
        pre_device_id=enrollment.pre_device_id,
        doh_domain=settings.DNS_DOMAIN,
        student_email=student_email,
    )

    logger.info(
        "Profile downloaded for token=%s student=%s pre_device_id=%s",
        token, enrollment.student_id, enrollment.pre_device_id,
    )

    return Response(
        content=profile_bytes,
        media_type="application/x-apple-aspen-config",
        headers={"Content-Disposition": 'attachment; filename="mihru.mobileconfig"'},
    )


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
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Invalid enrollment token")

    now = datetime.now(timezone.utc)

    if enrollment.used_at is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="Enrollment token has already been used")

    if enrollment.expires_at < now:
        raise HTTPException(status_code=status.HTTP_410_GONE, detail="Enrollment token has expired")

    result = await session.execute(
        select(Device).where(Device.udid == payload.udid)
    )
    if result.scalar_one_or_none() is not None:
        raise HTTPException(status_code=status.HTTP_409_CONFLICT, detail="Device with this UDID is already enrolled")

    # Use the pre_device_id from the profile if available so that DNS logs
    # recorded before MDM enrollment completes are linked to this device.
    device_kwargs: dict = dict(
        student_id=enrollment.student_id,
        udid=payload.udid,
        platform=payload.platform,
        name=payload.name,
        model=payload.model,
        os_version=payload.os_version,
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

    logger.info("Device enrolled: udid=%s student=%s", device.udid, device.student_id)
    return DataResponse(data=DeviceRead.model_validate(device))


@router.post("/checkin")
async def checkin(request: Request) -> dict:
    # TODO: auth method TBD — server authority vs device authority
    return {"commands": []}
