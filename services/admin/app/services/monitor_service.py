import asyncio
import logging
from datetime import datetime, timezone, timedelta
import httpx
from apscheduler.schedulers.asyncio import AsyncIOScheduler
from sqlalchemy import delete, select

from app.database import async_session_factory
from app.models.device import Device
from app.models.passkey_challenge import PasskeyChallenge
from app.services.alert_service import check_removal, score_checkin
from app.services.fcm import send_silent_push
from app.config import settings

logger = logging.getLogger(__name__)

_BATCH_SIZE = 50
_POKE_THRESHOLD_MINUTES = 10

async def _cleanup_passkey_challenges():
    """Delete expired passkey challenges."""
    async with async_session_factory() as session:
        try:
            result = await session.execute(
                delete(PasskeyChallenge).where(
                    PasskeyChallenge.expires_at < datetime.now(timezone.utc)
                )
            )
            rowcount = result.rowcount
            if rowcount:
                await session.commit()
                logger.info("Cleaned up %d expired passkey challenges", rowcount)
        except Exception as e:
            logger.error("Failed to cleanup passkey challenges: %s", e)

async def _poke_device(device: Device) -> None:
    """Send a push to wake up a silent device."""
    try:
        if device.platform == "ios" and settings.MDM_PUSH_TOPIC:
            # NanoMDM API call for APNS push
            async with httpx.AsyncClient() as client:
                resp = await client.put(
                    f"{settings.NANOMDM_API_URL}/v1/push/{device.udid}",
                    auth=("nanomdm", settings.NANOMDM_API_KEY) if settings.NANOMDM_API_KEY else None,  # type: ignore
                    timeout=5.0
                )
                if resp.status_code >= 400:
                    logger.warning(f"Failed to poke iOS device {device.udid}: {resp.status_code} {resp.text}")
                else:
                    logger.debug(f"Poked iOS device {device.udid}")
        elif device.platform == "android" and device.push_token:
            # FCM silent push
            await send_silent_push(device.push_token, {"action": "checkin"})
            logger.debug(f"Poked Android device {device.udid}")
    except Exception as e:
        logger.error(f"Error poking device {device.udid}: {e}")

async def monitor_task():
    """
    Background task to scan all active devices for timeouts and silence.
    Runs every minute. Processes devices in batches of 50 with a cooldown
    between batches to avoid DB spike.
    """
    async with async_session_factory() as session:
        try:
            result = await session.execute(
                select(Device).where(Device.status != "removed")
            )
            devices = result.scalars().all()
            now = datetime.now(timezone.utc)

            for i, device in enumerate(devices):
                # 1. Check if profile was removed (last_checkin > grace_period)
                removed = await check_removal(session, device, now)
                if removed:
                    await session.commit()
                    continue

                # 1.5 Poke if silent for a while
                if device.last_checkin:
                    last_checkin = device.last_checkin
                    if last_checkin.tzinfo is None:
                        last_checkin = last_checkin.replace(tzinfo=timezone.utc)
                    if (now - last_checkin) > timedelta(minutes=_POKE_THRESHOLD_MINUTES):
                        await _poke_device(device)

                # 2. Check for DNS silence during active schedule hours.
                await score_checkin(session, device, None, now)
                await session.commit()

                # Cooldown between batches to avoid overwhelming the DB
                if (i + 1) % _BATCH_SIZE == 0 and i + 1 < len(devices):
                    await asyncio.sleep(1)

        except Exception as e:
            logger.error("Error in monitor_task: %s", e, exc_info=True)
            await session.rollback()

def start_monitor():
    scheduler = AsyncIOScheduler()
    scheduler.add_job(monitor_task, 'interval', minutes=1)
    scheduler.add_job(_cleanup_passkey_challenges, 'interval', minutes=5)
    scheduler.start()
    logger.info("Monitor service started (1m device scan, 5m passkey cleanup)")
