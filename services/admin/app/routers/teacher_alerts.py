import uuid
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.alert import Alert
from app.models.device import Device
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_device
from app.schemas import DataResponse
from app.schemas.alert import AlertRead, AlertUpdate

router = APIRouter(prefix="/api/teacher", tags=["teacher-alerts"])


@router.get("/alerts", response_model=DataResponse[list[AlertRead]])
@limiter.limit("100/minute")
async def list_alerts(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[AlertRead]]:
    query = (
        select(Alert)
        .join(Device, Device.id == Alert.device_id)
        .join(User, User.id == Device.student_id)
        .where(Alert.resolved_at.is_(None))
        .order_by(Alert.triggered_at.desc())
    )
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)

    result = await session.execute(query)
    alerts = result.scalars().all()
    return DataResponse(data=[AlertRead.model_validate(a) for a in alerts])


@router.put("/alerts/{alert_id}", response_model=DataResponse[AlertRead])
@limiter.limit("100/minute")
async def update_alert(
    request: Request,
    alert_id: uuid.UUID,
    body: AlertUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[AlertRead]:
    result = await session.execute(select(Alert).where(Alert.id == alert_id))
    alert = result.scalar_one_or_none()
    if alert is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Alert not found"
        )

    await _get_owned_device(alert.device_id, teacher, session)

    if body.acknowledged is not None:
        alert.acknowledged = body.acknowledged
    if body.resolved_at is not None:
        alert.resolved_at = body.resolved_at

    await session.commit()
    await session.refresh(alert)
    return DataResponse(data=AlertRead.model_validate(alert))
