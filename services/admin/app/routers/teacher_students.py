import logging
import secrets
import uuid
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select, update
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.core.security import hash_password
from app.database import get_session
from app.models.device import Device
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_student
from app.schemas import DataResponse
from app.schemas.user import UserCreate, UserRead, UserUpdate

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher-students"])


@router.get("/students", response_model=DataResponse[list[UserRead]])
@limiter.limit("100/minute")
async def list_students(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[UserRead]]:
    query = select(User).where(User.role == "student", User.is_active == True)  # noqa: E712
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)
    result = await session.execute(query)
    students = result.scalars().all()
    return DataResponse(data=[UserRead.model_validate(s) for s in students])


@router.post(
    "/students",
    response_model=DataResponse[UserRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_student(
    request: Request,
    body: UserCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[UserRead]:
    if body.role != "student":
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="Teachers can only create student accounts",
        )

    password = body.password or secrets.token_urlsafe(24)
    student = User(
        name=body.name,
        surname=body.surname,
        password_hash=hash_password(password),
        role="student",
        created_by=teacher.id,
    )
    session.add(student)
    await session.commit()
    await session.refresh(student)
    logger.info("Teacher %s created student %s", teacher.id, student.id)
    return DataResponse(data=UserRead.model_validate(student))


@router.get("/students/{student_id}", response_model=DataResponse[UserRead])
@limiter.limit("100/minute")
async def get_student(
    request: Request,
    student_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[UserRead]:
    student = await _get_owned_student(student_id, teacher, session)
    return DataResponse(data=UserRead.model_validate(student))


@router.put("/students/{student_id}", response_model=DataResponse[UserRead])
@limiter.limit("100/minute")
async def update_student(
    request: Request,
    student_id: uuid.UUID,
    body: UserUpdate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[UserRead]:
    student = await _get_owned_student(student_id, teacher, session)
    if body.name is not None:
        student.name = body.name
    if body.surname is not None:
        student.surname = body.surname
    if body.is_active is not None:
        student.is_active = body.is_active
    await session.commit()
    await session.refresh(student)
    return DataResponse(data=UserRead.model_validate(student))


@router.delete("/students/{student_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_student(
    request: Request,
    student_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    student = await _get_owned_student(student_id, teacher, session)
    student.is_active = False
    # Deactivate all devices so they stop ingesting DNS logs and alerts.
    await session.execute(
        update(Device).where(Device.student_id == student_id).values(status="removed")
    )
    await session.commit()
    logger.info("Teacher %s soft-deleted student %s", teacher.id, student.id)
    return DataResponse(data={})
