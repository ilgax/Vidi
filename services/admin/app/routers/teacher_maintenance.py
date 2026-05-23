import logging
from typing import Annotated

from fastapi import APIRouter, Depends, Request
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.system_setting import SystemSetting
from app.models.user import User
from app.schemas import DataResponse

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher-maintenance"])


@router.get("/maintenance", response_model=DataResponse[bool])
@limiter.limit("30/minute")
async def get_maintenance_mode(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[bool]:
    result = await session.execute(
        select(SystemSetting).where(SystemSetting.key == "maintenance_mode")
    )
    setting = result.scalar_one_or_none()
    is_on = bool(setting.value == "true") if setting is not None else False
    return DataResponse(data=is_on)


@router.post("/maintenance", response_model=DataResponse[bool])
@limiter.limit("10/minute")
async def set_maintenance_mode(
    request: Request,
    is_on: bool,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[bool]:
    result = await session.execute(
        select(SystemSetting).where(SystemSetting.key == "maintenance_mode")
    )
    setting = result.scalar_one_or_none()
    if setting is None:
        setting = SystemSetting(key="maintenance_mode", value="false")
        session.add(setting)

    setting.value = "true" if is_on else "false"  # type: ignore[assignment]
    await session.commit()

    await audit(
        session,
        actor=teacher,
        action="maintenance_mode_toggle",
        details={"is_on": is_on},
    )
    logger.info("Teacher %s set maintenance mode to %s", teacher.id, is_on)
    return DataResponse(data=is_on)
