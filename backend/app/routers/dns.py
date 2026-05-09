import logging
import uuid
from datetime import datetime, timezone
from typing import Annotated, Optional

from fastapi import APIRouter, Depends, HTTPException, Request, status
from pydantic import BaseModel
from sqlalchemy import select
from sqlalchemy.exc import IntegrityError
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.limiter import limiter
from app.core.audit import audit
from app.core.ws_manager import manager as ws_manager
from app.database import get_session
from app.models.block_rule import BlockRule
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.dns_log import DNSLogCreate, DNSLogRead

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/dns", tags=["dns"])


def _require_dns_key(request: Request) -> None:
    """Verify the shared DNS API key sent by the DNS proxy.

    The DNS_API_KEY must be set in production to protect log ingestion
    and block-rule endpoints from unauthenticated access.
    """
    if not settings.DNS_API_KEY:
        raise HTTPException(
            status_code=status.HTTP_500_INTERNAL_SERVER_ERROR,
            detail="DNS_API_KEY is not configured",
        )
    if request.headers.get("X-DNS-Key") != settings.DNS_API_KEY:
        raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="Invalid DNS API key")


@router.post("/log", response_model=DataResponse[DNSLogRead])
@limiter.limit("500/minute")
async def ingest_dns_log(
    request: Request,
    payload: DNSLogCreate,
    session: Annotated[AsyncSession, Depends(get_session)],
    _: Annotated[None, Depends(_require_dns_key)],
) -> DataResponse[DNSLogRead]:
    result = await session.execute(
        select(Device).where(Device.id == payload.device_id)
    )
    device = result.scalar_one_or_none()
    if device is None:
        # Check if the device_id matches an EnrollmentToken that hasn't been linked to a device yet
        enrollment_result = await session.execute(
            select(EnrollmentToken).where(
                (EnrollmentToken.pre_device_id == payload.device_id) &
                (EnrollmentToken.device_id == None)
            )
        )
        enrollment = enrollment_result.scalar_one_or_none()
        if enrollment:
            # Auto-enroll: create a new device and link it to the token.
            # Use a savepoint so a concurrent request creating the same device
            # does not abort the outer transaction.
            device = Device(
                id=payload.device_id,
                student_id=enrollment.student_id,
                udid=str(payload.device_id),
                platform="ios",
                last_checkin=datetime.now(timezone.utc),
            )
            session.add(device)
            enrollment.device_id = device.id
            try:
                await session.flush()
            except IntegrityError:
                # Another request raced us — roll back the savepoint and reload
                await session.rollback()
                result = await session.execute(
                    select(Device).where(Device.id == payload.device_id)
                )
                device = result.scalar_one()
                logger.info("Auto-enroll race resolved: device %s already created", device.id)
            else:
                logger.info("Auto-enrolled iOS device: %s for student %s", device.id, device.student_id)
                # Audit: system auto-enrollment
                from app.models.audit_event import AuditEvent
                session.add(AuditEvent(
                    actor_id="system",
                    actor_role="system",
                    action="device.auto_enrolled",
                    target_type="device",
                    target_id=str(device.id),
                ))
        else:
            raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Device not found")

    log = DnsLog(
        device_id=payload.device_id,
        domain=payload.domain,
        blocked=payload.blocked,
    )
    session.add(log)

    # Update device heartbeat and IP info from the DNS query
    now = datetime.now(timezone.utc)
    device.last_checkin = now
    if payload.ip:
        device.last_ip = payload.ip
        from app.services.ip_intelligence import lookup
        from app.services.alert_service import score_checkin
        
        ip_info = await lookup(payload.ip)
        if ip_info:
            device.last_asn = ip_info.asn
            device.last_ip_type = ip_info.ip_type
        
        await score_checkin(session, device, ip_info, now)

    await session.commit()
    await session.refresh(log)

    logger.debug("DNS log ingested: device=%s domain=%s", payload.device_id, payload.domain)

    # Resolve the teacher (student's created_by) and broadcast
    student_result = await session.execute(
        select(User.created_by).where(User.id == device.student_id)
    )
    teacher_id = student_result.scalar_one_or_none()
    if teacher_id is not None:
        await ws_manager.broadcast(teacher_id, {
            "type": "dns_log",
            "data": DNSLogRead.model_validate(log).model_dump(mode="json"),
        })

    return DataResponse(data=DNSLogRead.model_validate(log))


class BlockEntry(BaseModel):
    domain: str
    device_id: Optional[uuid.UUID]  # None = applies to all devices


@router.get("/blocks", response_model=DataResponse[list[BlockEntry]])
@limiter.limit("60/minute")
async def list_blocks_for_dns(
    request: Request,
    session: Annotated[AsyncSession, Depends(get_session)],
    _: Annotated[None, Depends(_require_dns_key)],
) -> DataResponse[list[BlockEntry]]:
    """Return all active block rules with resolved device IDs.

    Global rules (student_id = NULL) are returned with device_id = None,
    meaning they apply to every device. Per-student rules are expanded to
    individual device UUIDs so the DNS proxy can do a simple lookup.
    """
    # Global rules — student_id IS NULL, expanded to all devices under the creating teacher
    global_result = await session.execute(
        select(BlockRule.domain, Device.id.label("device_id"))
        .join(User, (User.created_by == BlockRule.created_by) & (User.role == "student"))
        .join(Device, Device.student_id == User.id)
        .where(
            BlockRule.active == True,  # noqa: E712
            BlockRule.student_id == None,  # noqa: E711
        )
    )
    entries: list[BlockEntry] = [
        BlockEntry(domain=row.domain, device_id=row.device_id)
        for row in global_result.all()
    ]

    # Per-student rules — join to devices to get device UUIDs
    per_student_result = await session.execute(
        select(BlockRule.domain, Device.id.label("device_id"))
        .join(Device, Device.student_id == BlockRule.student_id)
        .where(
            BlockRule.active == True,  # noqa: E712
            BlockRule.student_id != None,  # noqa: E711
        )
    )
    entries.extend(
        BlockEntry(domain=row.domain, device_id=row.device_id)
        for row in per_student_result.all()
    )

    return DataResponse(data=entries)
