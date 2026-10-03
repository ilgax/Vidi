import logging
import uuid
from typing import Annotated

from fastapi import APIRouter, Depends, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core import runtime_settings
from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.schedule import Schedule
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_schedule, _get_owned_student
from app.schemas import DataResponse
from app.schemas.schedule import ScheduleCreate, ScheduleRead, ScheduleUpdate

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher-schedules"])


@router.get("/schedules", response_model=DataResponse[list[ScheduleRead]])
@limiter.limit("100/minute")
async def list_schedules(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[ScheduleRead]]:
    query = select(Schedule).join(User, User.id == Schedule.student_id)
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    result = await session.execute(query)
    schedules = result.scalars().all()
    return DataResponse(data=[ScheduleRead.model_validate(s) for s in schedules])


@router.post(
    "/schedules",
    response_model=DataResponse[ScheduleRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_schedule(
    request: Request,
    body: ScheduleCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[ScheduleRead]:
    await _get_owned_student(body.student_id, teacher, session)

    schedule = Schedule(
        student_id=body.student_id,
        days_of_week=body.days_of_week,
        start_time=body.start_time,
        end_time=body.end_time,
        timezone=body.timezone or runtime_settings.get("SCHOOL_TIMEZONE"),
    )
    session.add(schedule)
    await session.commit()
    await session.refresh(schedule)
    logger.info(
        "Teacher %s created schedule for student %s", teacher.id, body.student_id
    )
    return DataResponse(data=ScheduleRead.model_validate(schedule))


@router.put("/schedules/{schedule_id}", response_model=DataResponse[ScheduleRead])
@limiter.limit("100/minute")
async def update_schedule(
    request: Request,
    schedule_id: uuid.UUID,
    body: ScheduleUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[ScheduleRead]:
    schedule = await _get_owned_schedule(schedule_id, teacher, session)

    if body.days_of_week is not None:
        schedule.days_of_week = body.days_of_week
    if body.start_time is not None:
        schedule.start_time = body.start_time
    if body.end_time is not None:
        schedule.end_time = body.end_time
    if body.timezone is not None:
        schedule.timezone = body.timezone

    await session.commit()
    await session.refresh(schedule)
    return DataResponse(data=ScheduleRead.model_validate(schedule))


@router.delete("/schedules/{schedule_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_schedule(
    request: Request,
    schedule_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    schedule = await _get_owned_schedule(schedule_id, teacher, session)
    await session.delete(schedule)
    await session.commit()
    logger.info("Teacher %s deleted schedule %s", teacher.id, schedule_id)
    return DataResponse(data={})
