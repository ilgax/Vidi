import logging
import secrets
import uuid
from datetime import datetime, timedelta, timezone
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import assert_student_owned_by_teacher, require_teacher
from app.database import get_session
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.routers._teacher_helpers import _get_owned_student
from app.schemas import DataResponse
from app.schemas.token import EnrollmentTokenRead, TokenCreate

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/teacher", tags=["teacher-tokens"])


@router.post(
    "/tokens",
    response_model=DataResponse[EnrollmentTokenRead],
    status_code=status.HTTP_201_CREATED,
)
@limiter.limit("100/minute")
async def create_token(
    request: Request,
    body: TokenCreate,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[EnrollmentTokenRead]:
    await _get_owned_student(body.student_id, teacher, session)

    token = EnrollmentToken(
        token=secrets.token_urlsafe(6),
        student_id=body.student_id,
        created_by=teacher.id,
        created_at=datetime.now(timezone.utc),
        expires_at=datetime.now(timezone.utc)
        + timedelta(minutes=body.expires_in_minutes),
    )
    session.add(token)
    await session.commit()
    await session.refresh(token)

    logger.info(
        "Teacher %s created enrollment token for student %s",
        teacher.id,
        body.student_id,
    )
    await audit(
        session,
        actor=teacher,
        action="token.created",
        target_type="enrollment_token",
        target_id=str(token.id),
        details={"student_id": str(body.student_id)},
    )
    return DataResponse(data=EnrollmentTokenRead.model_validate(token))


@router.get("/tokens", response_model=DataResponse[list[EnrollmentTokenRead]])
@limiter.limit("100/minute")
async def list_tokens(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[list[EnrollmentTokenRead]]:
    query = select(EnrollmentToken).join(User, User.id == EnrollmentToken.student_id)
    if teacher.role != "dev":
        query = query.where(User.created_by == teacher.id)

    result = await session.execute(query)
    tokens = result.scalars().all()
    return DataResponse(data=[EnrollmentTokenRead.model_validate(t) for t in tokens])


@router.delete("/tokens/{token_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_token(
    request: Request,
    token_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    result = await session.execute(
        select(EnrollmentToken).where(EnrollmentToken.id == token_id)
    )
    enrollment = result.scalar_one_or_none()
    if enrollment is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Token not found"
        )

    result_user = await session.execute(
        select(User).where(User.id == enrollment.student_id, User.role == "student")
    )
    student = result_user.scalar_one_or_none()
    if student is None:
        raise HTTPException(
            status_code=status.HTTP_404_NOT_FOUND, detail="Token not found"
        )
    assert_student_owned_by_teacher(student, teacher)

    await session.delete(enrollment)
    await session.commit()
    logger.info("Teacher %s deleted enrollment token %s", teacher.id, token_id)
    return DataResponse(data={})
