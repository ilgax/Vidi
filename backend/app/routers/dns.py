import logging
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.database import get_session
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.schemas import DataResponse
from app.schemas.dns_log import DNSLogCreate, DNSLogRead

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/dns", tags=["dns"])


@router.post("/log", response_model=DataResponse[DNSLogRead])
@limiter.limit("500/minute")
async def ingest_dns_log(
    request: Request,
    payload: DNSLogCreate,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[DNSLogRead]:
    # Verify the device exists — CoreDNS plugin must know the device UUID
    result = await session.execute(
        select(Device).where(Device.id == payload.device_id)
    )
    if result.scalar_one_or_none() is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND,
            detail="Device not found",
        )

    log = DnsLog(
        device_id=payload.device_id,
        domain=payload.domain,
        blocked=payload.blocked,
    )
    session.add(log)
    await session.commit()
    await session.refresh(log)

    logger.debug("DNS log ingested: device=%s domain=%s", payload.device_id, payload.domain)
    return DataResponse(data=DNSLogRead.model_validate(log))
