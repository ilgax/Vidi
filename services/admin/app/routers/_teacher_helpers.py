import uuid
from typing import Annotated

from fastapi import Depends, HTTPException, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.permissions import (
    assert_device_owned_by_teacher,
    assert_student_owned_by_teacher,
)
from app.database import get_session
from app.models.device import Device
from app.models.schedule import Schedule
from app.models.user import User


async def _get_owned_student(
    student_id: uuid.UUID,
    teacher: User,
    session: Annotated[AsyncSession, Depends(get_session)],
    include_inactive: bool = False,
) -> User:
    query = select(User).where(User.id == student_id, User.role == "student")
    if not include_inactive:
        query = query.where(User.is_active)
    result = await session.execute(query)
    student = result.scalar_one_or_none()
    if student is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Student not found"
        )
    assert_student_owned_by_teacher(student, teacher)
    return student


async def _get_owned_device(
    device_id: uuid.UUID,
    teacher: User,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> Device:
    result = await session.execute(select(Device).where(Device.id == device_id))
    device = result.scalar_one_or_none()
    if device is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Device not found"
        )
    await assert_device_owned_by_teacher(device, teacher, session)
    return device


async def _get_owned_schedule(
    schedule_id: uuid.UUID,
    teacher: User,
    session: Annotated[AsyncSession, Depends(get_session)],
) -> Schedule:
    result = await session.execute(select(Schedule).where(Schedule.id == schedule_id))
    schedule = result.scalar_one_or_none()
    if schedule is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Schedule not found"
        )
    owner = (
        await session.execute(select(User).where(User.id == schedule.student_id))
    ).scalar_one_or_none()
    if owner is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Student not found"
        )
    assert_student_owned_by_teacher(owner, teacher)
    return schedule


async def _assert_filters_owned(
    session: AsyncSession,
    teacher: User,
    device_id: uuid.UUID | None,
    student_id: uuid.UUID | None,
) -> None:
    """Reject device/student query filters the teacher does not own (dev bypasses)."""
    if teacher.role == "dev":
        return
    if device_id is not None:
        await _get_owned_device(device_id, teacher, session)
    if student_id is not None:
        await _get_owned_student(student_id, teacher, session)
