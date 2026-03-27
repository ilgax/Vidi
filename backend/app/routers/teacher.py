import logging
import uuid
from datetime import datetime, timedelta, timezone
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import assert_student_owned_by_teacher, require_teacher
from app.core.security import hash_password
from app.database import get_session
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.token import EnrollmentTokenRead, TokenCreate
from app.schemas.user import UserCreate, UserRead, UserUpdate

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher"])


# ── Students ──────────────────────────────────────────────────────────────────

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


@router.post("/students", response_model=DataResponse[UserRead], status_code=status.HTTP_201_CREATED)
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

    result = await session.execute(
        select(User).where(User.email == body.email)
    )
    if result.scalar_one_or_none() is not None:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="Email already in use",
        )

    student = User(
        email=body.email,
        password_hash=hash_password(body.password),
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
    result = await session.execute(
        select(User).where(User.id == student_id, User.role == "student")
    )
    student = result.scalar_one_or_none()
    if student is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Student not found")

    assert_student_owned_by_teacher(student, teacher)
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
    result = await session.execute(
        select(User).where(User.id == student_id, User.role == "student")
    )
    student = result.scalar_one_or_none()
    if student is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Student not found")

    assert_student_owned_by_teacher(student, teacher)

    if body.email is not None:
        student.email = body.email
    if body.is_active is not None:
        student.is_active = body.is_active

    await session.commit()
    await session.refresh(student)
    return DataResponse(data=UserRead.model_validate(student))


@router.delete("/students/{student_id}", response_model=DataResponse[None])
@limiter.limit("100/minute")
async def delete_student(
    request: Request,
    student_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[None]:
    result = await session.execute(
        select(User).where(User.id == student_id, User.role == "student")
    )
    student = result.scalar_one_or_none()
    if student is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Student not found")

    assert_student_owned_by_teacher(student, teacher)

    student.is_active = False
    await session.commit()

    logger.info("Teacher %s soft-deleted student %s", teacher.id, student.id)
    return DataResponse(data=None)


# ── Tokens ────────────────────────────────────────────────────────────────────

@router.post("/tokens", response_model=DataResponse[EnrollmentTokenRead], status_code=status.HTTP_201_CREATED)
@limiter.limit("100/minute")
async def create_token(
    request: Request,
    body: TokenCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[EnrollmentTokenRead]:
    result = await session.execute(
        select(User).where(User.id == body.student_id, User.role == "student")
    )
    student = result.scalar_one_or_none()
    if student is None:
        raise HTTPException(status_code=status.HTTP_404_NOT_FOUND, detail="Student not found")

    assert_student_owned_by_teacher(student, teacher)

    token = EnrollmentToken(
        token=str(uuid.uuid4()),
        student_id=body.student_id,
        created_by=teacher.id,
        expires_at=datetime.now(timezone.utc) + timedelta(minutes=15),
    )
    session.add(token)
    await session.commit()
    await session.refresh(token)

    logger.info("Teacher %s created enrollment token for student %s", teacher.id, body.student_id)
    return DataResponse(data=EnrollmentTokenRead.model_validate(token))


@router.get("/tokens", response_model=DataResponse[list[EnrollmentTokenRead]])
@limiter.limit("100/minute")
async def list_tokens(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[EnrollmentTokenRead]]:
    # Join through student to enforce teacher ownership
    query = (
        select(EnrollmentToken)
        .join(User, User.id == EnrollmentToken.student_id)
    )
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)

    result = await session.execute(query)
    tokens = result.scalars().all()
    return DataResponse(data=[EnrollmentTokenRead.model_validate(t) for t in tokens])
