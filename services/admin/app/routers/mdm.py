import logging
import uuid
from datetime import datetime, timezone
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Query, Request, Response, status
from sqlalchemy import select, text
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.limiter import limiter
from app.database import get_session
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.device import CheckinRequest, CheckinResponse, DeviceRead
from app.schemas.token import EnrollRequest
from app.services.cert_service import extract_cn_from_pem, generate_device_p12
from app.services.profile_generator import generate_profile

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/mdm", tags=["mdm"])


# ── Profile download ──────────────────────────────────────────────────────────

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

    On first request:
    - A ``pre_device_id`` UUID is assigned and embedded into the profile.
    - A per-device RSA-2048 identity cert (CN = str(pre_device_id)) is
      generated, signed by the Vidi CA, and stored as PKCS#12 in
      ``enrollment_tokens.identity_p12``.

    On subsequent requests for the same token, both values are reused so
    the device always receives the same identity credential.

    Requires CA_CERT_PEM and CA_KEY_PEM to be set in .env.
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

    # Assign a stable pre_device_id and identity cert on first download.
    if enrollment.pre_device_id is None:
        enrollment.pre_device_id = uuid.uuid4()

    if enrollment.identity_p12 is None:
        try:
            enrollment.identity_p12 = generate_device_p12(enrollment.pre_device_id)
        except RuntimeError as exc:
            logger.error("Failed to generate device P12: %s", exc)
            raise HTTPException(
                status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
                detail="Failed to generate device identity certificate. Configure CA_CERT_PATH/CA_KEY_PATH or CA_CERT_PEM/CA_KEY_PEM.",
            ) from exc

        await session.commit()
        await session.refresh(enrollment)

    # Mark token as used immediately.
    enrollment.used_at = datetime.now(timezone.utc)
    await session.commit()

    # Fetch student name for the profile display name.
    student_result = await session.execute(
        select(User.name).where(User.id == enrollment.student_id)
    )
    student_name: str = student_result.scalar_one_or_none() or "Unknown"

    # Detect language from Accept-Language header
    accept_lang = request.headers.get("Accept-Language", "en")
    lang = "tr" if "tr" in accept_lang.lower() else "en"

    profile_bytes = generate_profile(
        pre_device_id=enrollment.pre_device_id,
        doh_domain=settings.DNS_DOMAIN,
        student_name=student_name,
        mdm_server_url=settings.MDM_SERVER_URL,
        identity_p12=enrollment.identity_p12,
        lang=lang,
    )

    logger.info(
        "Profile downloaded: token=%s student=%s pre_device_id=%s",
        token,
        enrollment.student_id,
        enrollment.pre_device_id,
    )

    return Response(
        content=profile_bytes,
        media_type="application/x-apple-aspen-config",
        headers={"Content-Disposition": 'attachment; filename="sayackacnet.mobileconfig"'},
    )



# ── NanoMDM webhook ───────────────────────────────────────────────────────────

@router.post("/event")
async def nanomdm_event(
    request: Request,
    session: Annotated[AsyncSession, Depends(get_session)],
    key: str = Query(default=""),
) -> dict:
    """Receive MDM lifecycle events from NanoMDM.

    NanoMDM is configured with:
        -webhook-url http://backend:8000/api/mdm/event?key=<NANOMDM_WEBHOOK_KEY>

    The query parameter acts as a shared secret authenticating the internal
    NanoMDM → backend call.  No JWT required (devices are not users).

    Handled topics:
    - mdm.Authenticate  — device first contacts NanoMDM; cert stored in nano_devices.
                          We resolve UDID → pre_device_id via the cert CN and create
                          the Device record.
    - mdm.TokenUpdate   — device is fully enrolled (or re-enrolled); update last_checkin.
    - mdm.Connect       — periodic heartbeat poll; update last_checkin, run scoring.
    - mdm.CheckOut      — profile removed; mark device as removed.
    """
    if key != settings.NANOMDM_WEBHOOK_KEY:
        raise HTTPException(status_code=status.HTTP_401_UNAUTHORIZED, detail="Invalid webhook key")

    body = await request.json()
    topic: str = body.get("topic", "")
    enrollment_id: str = body.get("enrollment_id", "")  # device UDID
    raw_payload_b64: str = body.get("raw_payload", "")

    logger.debug("NanoMDM webhook: topic=%s enrollment_id=%s", topic, enrollment_id)

    if not enrollment_id:
        logger.warning("NanoMDM webhook missing enrollment_id, topic=%s", topic)
        return {"ok": True}

    udid = enrollment_id

    if topic == "mdm.Authenticate":
        await _handle_authenticate(session, udid)

    elif topic == "mdm.TokenUpdate":
        await _handle_token_update(session, udid)

    elif topic == "mdm.Connect":
        await _handle_connect(session, udid)

    elif topic == "mdm.CheckOut":
        await _handle_checkout(session, udid, raw_payload_b64)

    else:
        logger.debug("NanoMDM webhook: unhandled topic=%s", topic)

    return {"ok": True}


async def _resolve_device_by_udid(
    session: AsyncSession,
    udid: str,
) -> Device | None:
    """Look up a Device row by its Apple UDID."""
    result = await session.execute(
        select(Device).where(Device.udid == udid)
    )
    return result.scalar_one_or_none()


async def _handle_authenticate(session: AsyncSession, udid: str) -> None:
    """Create the Device record when a device first authenticates with NanoMDM.

    Flow:
    1. NanoMDM has already stored the device's identity cert PEM in
       nano_devices.identity_cert by the time this webhook fires.
    2. We query that table directly (shared PostgreSQL), parse the cert,
       and extract the CN which equals str(pre_device_id).
    3. We find the matching EnrollmentToken by pre_device_id and create
       the Device row, consuming the token.
    """
    # Skip if device already exists (idempotent — may fire twice on retry).
    if await _resolve_device_by_udid(session, udid) is not None:
        logger.debug("Authenticate: device already exists for UDID %s", udid)
        return

    # Read identity cert from NanoMDM's table (shared PostgreSQL, nano_ prefix).
    try:
        result = await session.execute(
            text("SELECT identity_cert FROM nano_devices WHERE id = :udid"),
            {"udid": udid},
        )
        cert_pem: str | None = result.scalar_one_or_none()
    except Exception as exc:
        # Check if it's "table does not exist"
        if "does not exist" in str(exc).lower():
            logger.error(
                "Authenticate: nano_devices table does not exist. "
                "Ensure NanoMDM is sharing the same database and migrations are run. "
                "Error: %s", exc
            )
        else:
            logger.error("Authenticate: failed to query nano_devices: %s", exc)
        return

    if cert_pem is None:
        logger.warning(
            "Authenticate: nano_devices has no identity_cert for UDID %s — "
            "NanoMDM may not have committed yet; TokenUpdate will retry.",
            udid,
        )
        return

    try:
        cn = extract_cn_from_pem(cert_pem)
        pre_device_id = uuid.UUID(cn)
    except Exception as exc:
        logger.error("Authenticate: failed to parse cert CN for UDID %s: %s", udid, exc)
        return

    # Find the enrollment token for this pre_device_id.
    token_result = await session.execute(
        select(EnrollmentToken).where(
            EnrollmentToken.pre_device_id == pre_device_id,
            EnrollmentToken.used_at.is_(None),
        )
    )
    enrollment = token_result.scalar_one_or_none()

    if enrollment is None:
        logger.warning(
            "Authenticate: no unused enrollment token for pre_device_id=%s UDID=%s",
            pre_device_id,
            udid,
        )
        return

    # Verify the token has not expired.
    now = datetime.now(timezone.utc)
    if enrollment.expires_at < now:
        logger.warning(
            "Authenticate: enrollment token expired for pre_device_id=%s UDID=%s",
            pre_device_id,
            udid,
        )
        return

    # Fetch student info to confirm the student still exists and is active.
    student_result = await session.execute(
        select(User).where(User.id == enrollment.student_id, User.is_active.is_(True))
    )
    student = student_result.scalar_one_or_none()
    if student is None:
        logger.warning(
            "Authenticate: student %s not found or inactive for UDID=%s",
            enrollment.student_id,
            udid,
        )
        return

    # Create the device using the pre_device_id as the PK so DNS logs already
    # recorded before MDM enrollment link correctly.
    device = Device(
        id=pre_device_id,
        student_id=enrollment.student_id,
        udid=udid,
        platform="ios",
        last_checkin=now,
    )
    session.add(device)
    await session.flush()

    enrollment.used_at = now
    enrollment.device_id = device.id

    await session.commit()
    logger.info(
        "Device enrolled via MDM: udid=%s pre_device_id=%s student=%s",
        udid,
        pre_device_id,
        enrollment.student_id,
    )


async def _handle_token_update(session: AsyncSession, udid: str) -> None:
    """Handle TokenUpdate — device has completed enrollment or re-enrolled.

    Also serves as a fallback enrollment path in case the Authenticate
    webhook fired before NanoMDM had committed the identity cert to
    nano_devices (race condition guard).
    """
    device = await _resolve_device_by_udid(session, udid)

    if device is None:
        # Authenticate handler did not create the device — retry the cert lookup.
        logger.info("TokenUpdate: device not found for UDID %s — retrying Authenticate path", udid)
        await _handle_authenticate(session, udid)
        return

    now = datetime.now(timezone.utc)
    device.last_checkin = now
    if device.status == "removed":
        device.status = "active"

    await session.commit()
    logger.info("TokenUpdate: last_checkin updated for UDID=%s", udid)


async def _handle_connect(session: AsyncSession, udid: str) -> None:
    """Handle Connect (periodic device poll) — the MDM heartbeat.

    Updates last_checkin and runs suspicion scoring (DNS-silence signal).
    IP-based scoring is deferred: the device IP is not available in the
    webhook payload.  It will be wired up as part of the production Nginx
    setup once the real client IP can be forwarded from NanoMDM.

    TODO: pass device IP from Nginx → NanoMDM → webhook and call
          ip_intelligence.lookup() + score_checkin() with the full IPInfo.
    """
    device = await _resolve_device_by_udid(session, udid)
    if device is None:
        logger.warning("Connect: unknown UDID %s", udid)
        return

    now = datetime.now(timezone.utc)
    device.last_checkin = now

    await session.flush()

    # Run scoring with ip_info=None — only DNS-silence and prior-alert signals
    # will contribute to the score until IP forwarding is configured.
    from app.services.alert_service import score_checkin
    await score_checkin(session=session, device=device, ip_info=None, now=now)

    await session.commit()
    logger.debug("Connect: heartbeat processed for UDID=%s", udid)


async def _handle_checkout(
    session: AsyncSession,
    udid: str,
    raw_payload_b64: str,
) -> None:
    """Handle CheckOut — the student removed the profile.

    iOS sends a CheckOut MDM message because CheckOutWhenRemoved=True in the
    profile.  We mark the device removed and create a 'removed' alert
    immediately, rather than waiting for the grace period to expire.
    """
    device = await _resolve_device_by_udid(session, udid)
    if device is None:
        logger.warning("CheckOut: unknown UDID %s", udid)
        return

    if device.status == "removed":
        logger.debug("CheckOut: device already marked removed, UDID=%s", udid)
        return

    from app.models.alert import Alert

    now = datetime.now(timezone.utc)
    device.status = "removed"

    alert = Alert(
        device_id=device.id,
        type="removed",
        score=4,
        triggered_at=now,
    )
    session.add(alert)
    await session.flush()
    await session.refresh(alert)

    # Broadcast alert over WebSocket and send FCM push if threshold met.
    from app.models.user import User
    from app.core.ws_manager import manager as ws_manager

    teacher_row = await session.execute(
        select(User.id, User.fcm_token).where(
            User.id == (
                select(User.created_by).where(User.id == device.student_id).scalar_subquery()
            )
        )
    )
    teacher = teacher_row.one_or_none()

    if teacher is not None:
        teacher_id, teacher_fcm_token = teacher
        await ws_manager.broadcast(teacher_id, {
            "type": "alert",
            "data": {
                "id": str(alert.id),
                "device_id": str(alert.device_id),
                "type": alert.type,
                "score": alert.score,
                "triggered_at": alert.triggered_at.isoformat() if alert.triggered_at else None,
                "acknowledged": alert.acknowledged,
                "resolved_at": None,
            },
        })

        if alert.score >= settings.FCM_THRESHOLD and teacher_fcm_token:
            from app.services.fcm import send_push
            await send_push(
                fcm_token=teacher_fcm_token,
                title="Sayaç Kaç Net — Profil Kaldırıldı",
                body=f"{device.name or device.id} isimli cihaz izleme profilini kaldırdı.",
            )

    await session.commit()
    logger.info("CheckOut: device marked removed, alert created. UDID=%s", udid)


# ── Legacy enrollment endpoint (Android v2) ───────────────────────────────────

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

    logger.info("Device enrolled (legacy): udid=%s student=%s", device.udid, device.student_id)
    return DataResponse(data=DeviceRead.model_validate(device))


# ── MDM checkin stub ──────────────────────────────────────────────────────────

@router.post("/checkin", response_model=DataResponse[CheckinResponse])
@limiter.limit("100/minute")
async def checkin(
    request: Request,
    session: Annotated[AsyncSession, Depends(get_session)],
    payload: CheckinRequest = CheckinRequest(),
) -> DataResponse[CheckinResponse]:
    """Device heartbeat (Android v2).

    Updates last_checkin, last_ip, and metadata. Triggers suspicion scoring.
    Requires X-Device-ID header (UUID) to identify the device.
    """
    device_id_str = request.headers.get("X-Device-ID")
    if not device_id_str:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="Missing X-Device-ID header")

    try:
        device_id = uuid.UUID(device_id_str)
    except ValueError:
        raise HTTPException(status_code=status.HTTP_400_BAD_REQUEST, detail="Invalid X-Device-ID format")

    result = await session.execute(
        select(Device).where(Device.id == device_id)
    )
    device = result.scalar_one_or_none()
    if device is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Device not found")

    now = datetime.now(timezone.utc)
    device.last_checkin = now
    
    # Update IP
    client_ip = request.client.host if request.client else None
    if client_ip:
        device.last_ip = client_ip

    # Update metadata if provided
    if payload.os_version:
        device.os_version = payload.os_version
    if payload.model:
        device.model = payload.model
    if payload.name:
        device.name = payload.name

    await session.flush()

    # Run scoring
    ip_info = None
    if client_ip:
        from app.services.ip_intelligence import lookup
        ip_info = await lookup(client_ip)
        if ip_info:
            device.last_asn = ip_info.asn
            device.last_ip_type = ip_info.ip_type

    from app.services.alert_service import score_checkin
    await score_checkin(session=session, device=device, ip_info=ip_info, now=now)

    await session.commit()
    await session.refresh(device)

    logger.debug("Android checkin: device=%s status=%s", device.id, device.status)
    return DataResponse(data=CheckinResponse(status=device.status))
