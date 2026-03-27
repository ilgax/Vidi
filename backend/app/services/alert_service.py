"""
Suspicion scoring and alert generation.

Called after every device checkin once IP intelligence has been resolved.
Computes a score from the signals defined in CLAUDE.md and creates an Alert
row if the threshold is reached. Also handles device status transitions and
the removal detection (no checkin beyond grace_period_mins).
"""

import logging
from datetime import datetime, timezone

from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.models.alert import Alert
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.schedule import Schedule
from app.services.ip_intelligence import IPInfo

logger = logging.getLogger(__name__)

# Score thresholds
ALERT_THRESHOLD = 4
FCM_THRESHOLD = 6   # TODO: send FCM push when score >= 6


async def _has_prior_unresolved_alert(session: AsyncSession, device_id: object) -> bool:
    result = await session.execute(
        select(Alert).where(
            Alert.device_id == device_id,
            Alert.resolved_at.is_(None),
        )
    )
    return result.scalar_one_or_none() is not None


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
        import backports.zoneinfo as zoneinfo  # type: ignore[no-redef]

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
        score += 3
        if ip_info.ip_type == "vpn" or ip_info.is_vpn:
            score += 3  # known VPN provider ASN (+3 on top)
            alert_type = "vpn_suspected"
        elif ip_info.ip_type == "tor":
            alert_type = "vpn_suspected"

    # ── Signal: ASN changed residential → different residential ────────────
    if (
        ip_info is not None
        and ip_info.ip_type == "residential"
        and device.last_asn
        and device.last_asn != ip_info.asn
    ):
        score += 1

    # ── Signal: IP geolocation changed country ─────────────────────────────
    if (
        ip_info is not None
        and ip_info.country
        and device.last_ip
        and device.last_ip != ip_info.ip
    ):
        # We don't cache the old country separately; we detect it by comparing
        # the new country against what ipapi.is returns for the previous IP.
        # For simplicity we only fire this if we had a prior ASN and it changed
        # and the new type indicates it's suspicious — a full country comparison
        # would require a second lookup. Mark as TODO for now.
        pass  # TODO: compare country codes across checkins to apply +4

    # ── Signal: DNS silence during active hours ─────────────────────────────
    if await _is_in_active_hours(session, device, now):
        if await _dns_silence(session, device, now):
            score += 2
            alert_type = "silent"

    # ── Signal: device previously flagged ──────────────────────────────────
    if await _has_prior_unresolved_alert(session, device.id):
        score += 1

    if score < ALERT_THRESHOLD:
        return score

    # ── Fire alert ─────────────────────────────────────────────────────────
    alert = Alert(
        device_id=device.id,
        type=alert_type,
        score=score,
    )
    session.add(alert)

    # Update device status to reflect the suspicion
    if alert_type == "vpn_suspected":
        device.status = "vpn_suspected"
    elif alert_type == "silent":
        device.status = "silent"

    await session.flush()

    if score >= FCM_THRESHOLD:
        # TODO: send FCM push notification to teacher
        logger.warning(
            "High-score alert (score=%d) for device=%s — FCM push not yet implemented",
            score, device.id,
        )

    logger.info(
        "Alert created: device=%s type=%s score=%d", device.id, alert_type, score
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
    if now - device.last_checkin <= grace:
        return False

    device.status = "removed"
    alert = Alert(
        device_id=device.id,
        type="removed",
        score=4,
    )
    session.add(alert)
    await session.flush()

    logger.info("Device marked removed: device=%s", device.id)
    return True
