import logging
from datetime import datetime, timezone

from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.config import settings
from app.core.ws_manager import manager as ws_manager
from app.models.alert import Alert
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.schedule import Schedule
from app.models.user import User
from app.services.ip_intelligence import IPInfo

logger = logging.getLogger(__name__)


async def _has_prior_unresolved_alert(session: AsyncSession, device_id: object) -> bool:
    result = await session.execute(
        select(Alert).where(
            Alert.device_id == device_id,
            Alert.resolved_at.is_(None),
        )
    )
    return result.scalars().first() is not None


async def _is_in_active_hours(
    session: AsyncSession,
    device: Device,
    now: datetime,
) -> bool:
    """Return True if now falls inside any of the student's schedules."""
    result = await session.execute(
        select(Schedule).where(Schedule.student_id == device.student_id)
    )
    schedules = result.scalars().all()
    if not schedules:
        # No schedule means always monitored
        return True

    try:
        import zoneinfo
    except ImportError:
        import backports.zoneinfo as zoneinfo  # type: ignore

    for sched in schedules:
        try:
            tz = zoneinfo.ZoneInfo(sched.timezone)
        except Exception:
            continue
        local_now = now.astimezone(tz)
        weekday = local_now.weekday()  # 0=Monday … 6=Sunday
        # Convert Python weekday to our 0=Sun … 6=Sat convention
        dow = (weekday + 1) % 7
        if dow not in sched.days_of_week:
            continue
        local_time = local_now.time().replace(tzinfo=None)
        if sched.start_time <= local_time <= sched.end_time:
            return True

    return False


async def _dns_silence(
    session: AsyncSession,
    device: Device,
    now: datetime,
) -> bool:
    """Return True if the device has no DNS logs in the last grace_period_mins."""
    from datetime import timedelta
    cutoff = now - timedelta(minutes=device.grace_period_mins)
    result = await session.execute(
        select(DnsLog).where(
            DnsLog.device_id == device.id,
            DnsLog.queried_at >= cutoff,
        ).limit(1)
    )
    return result.scalar_one_or_none() is None


async def score_checkin(
    session: AsyncSession,
    device: Device,
    ip_info: IPInfo | None,
    now: datetime | None = None,
) -> int:
    """
    Compute suspicion score for a checkin event and create an Alert if needed.

    Returns the computed score (0 if nothing suspicious).
    """
    if now is None:
        now = datetime.now(timezone.utc)

    score = 0
    alert_type = "vpn_suspected"

    # ── Signal: ASN changed to datacenter/VPN ──────────────────────────────
    if ip_info is not None and ip_info.ip_type in ("datacenter", "vpn", "tor"):
        score += settings.SCORE_DATACENTER_ASN
        if ip_info.ip_type == "vpn" or ip_info.is_vpn:
            score += settings.SCORE_VPN_PROVIDER  # known VPN provider ASN (stacks)
            alert_type = "vpn_suspected"
        elif ip_info.ip_type == "tor":
            alert_type = "vpn_suspected"

    # ── Signal: residential IP on a foreign ASN ────────────────────────────
    # Domestic ISP switches (home → school → mobile) are normal and score nothing.
    # A Turkish student appearing on a foreign residential ISP is suspicious.
    if (
        ip_info is not None
        and ip_info.ip_type == "residential"
        and ip_info.country
        and ip_info.country != settings.EXPECTED_COUNTRY
    ):
        score += settings.SCORE_FOREIGN_RESIDENTIAL

    # ── Signal: IP resolves outside expected country ────────────────────────
    # Catches VPNs that ipapi.is doesn't flag by type but route through foreign exit nodes.
    if (
        ip_info is not None
        and ip_info.country
        and ip_info.country != settings.EXPECTED_COUNTRY
    ):
        score += settings.SCORE_FOREIGN_COUNTRY
        alert_type = "vpn_suspected"

    # ── Signal: DNS silence during active hours ─────────────────────────────
    if await _is_in_active_hours(session, device, now):
        if await _dns_silence(session, device, now):
            score += settings.SCORE_DNS_SILENCE
            alert_type = "silent"

    # ── Signal: device previously flagged ──────────────────────────────────
    if await _has_prior_unresolved_alert(session, device.id):
        score += settings.SCORE_PRIOR_ALERT

    if score < settings.ALERT_THRESHOLD:
        return score

    # ── Fire alert ─────────────────────────────────────────────────────────
    alert = Alert(
        device_id=device.id,
        type=alert_type,
        score=score,
        triggered_at=now,
    )
    session.add(alert)

    # Update device status to reflect the suspicion
    if alert_type == "vpn_suspected":
        device.status = "vpn_suspected"
    elif alert_type == "silent":
        device.status = "silent"

    await session.flush()
    await session.refresh(alert)

    logger.info(
        "Alert created: device=%s type=%s score=%d", device.id, alert_type, score
    )

    # Look up the teacher (the user who created the student)
    teacher_row = await session.execute(
        select(User.id, User.fcm_token).where(User.id == (
            select(User.created_by).where(User.id == device.student_id).scalar_subquery()
        ))
    )
    teacher = teacher_row.one_or_none()

    if teacher is not None:
        teacher_id, teacher_fcm_token = teacher

        # Broadcast over WebSocket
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

        # FCM push for high-score alerts
        if score >= settings.FCM_THRESHOLD and teacher_fcm_token:
            from app.services.fcm import send_push
            alert_name = {
                "vpn_suspected": "VPN Şüphesi",
                "silent": "Sessizlik",
                "removed": "Kaldırıldı"
            }.get(alert_type, alert_type.replace('_', ' '))
            
            await send_push(
                fcm_token=teacher_fcm_token,
                title="Sayaç Kaç Net — Yüksek Risk Uyarısı",
                body=f"{device.name or device.id} isimli cihaz {score} puan aldı ({alert_name})",
            )

    return score


async def check_removal(
    session: AsyncSession,
    device: Device,
    now: datetime | None = None,
) -> bool:
    """
    Check if a device should be marked as removed due to checkin timeout.

    Should be called periodically (e.g. from a background task or on every
    teacher dashboard poll). Returns True if the device was transitioned to
    'removed'.
    """
    if now is None:
        now = datetime.now(timezone.utc)

    if device.status == "removed":
        return False

    if device.last_checkin is None:
        return False

    from datetime import timedelta
    grace = timedelta(minutes=device.grace_period_mins)
    # Ensure TZ-aware comparison
    if now.tzinfo is None:
        now = now.replace(tzinfo=timezone.utc)
    
    last_checkin = device.last_checkin
    assert last_checkin is not None
    
    # Ensure TZ-aware comparison
    if now.tzinfo is None:
        now = now.replace(tzinfo=timezone.utc)
    
    if last_checkin.tzinfo is None:
        last_checkin = last_checkin.replace(tzinfo=timezone.utc)

    if now - last_checkin <= grace:
        return False

    device.status = "removed"
    alert = Alert(
        device_id=device.id,
        type="removed",
        score=4,
        triggered_at=now,
    )
    session.add(alert)
    await session.flush()

    logger.info("Device marked removed: device=%s", device.id)
    return True
