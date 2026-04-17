import logging
from datetime import datetime, timezone
from apscheduler.schedulers.asyncio import AsyncIOScheduler
from sqlalchemy import select

from app.database import async_session_factory
from app.models.device import Device
from app.services.alert_service import check_removal, score_checkin

logger = logging.getLogger(__name__)

async def monitor_task():
    """
    Background task to scan all active devices for timeouts and silence.
    Runs every minute.
    """
    async with async_session_factory() as session:
        try:
            # Fetch all devices that aren't already marked removed
            result = await session.execute(
                select(Device).where(Device.status != "removed")
            )
            devices = result.scalars().all()
            now = datetime.now(timezone.utc)
            
            for device in devices:
                # 1. Check if profile was removed (last_checkin > grace_period)
                # This transitions device to 'removed' and creates an alert.
                removed = await check_removal(session, device, now)
                if removed:
                    await session.commit()
                    continue
                
                # 2. Check for DNS silence during active schedule hours.
                # score_checkin handles scoring, alert creation, and status updates.
                # Passing ip_info=None because this is a background check, not a real checkin.
                await score_checkin(session, device, None, now)
                await session.commit()
                
        except Exception as e:
            logger.error("Error in monitor_task: %s", e, exc_info=True)
            await session.rollback()

def start_monitor():
    scheduler = AsyncIOScheduler()
    # Run once a minute
    scheduler.add_job(monitor_task, 'interval', minutes=1)
    scheduler.start()
    logger.info("Monitor service started (1m interval)")
