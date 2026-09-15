import logging
import secrets
import uuid
from datetime import UTC, datetime, timedelta
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.ios_dns import configuration_response, current_ios_dns, snapshot_ios_dns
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


@router.get("/ios-dns-config", response_model=DataResponse[dict])
async def get_ios_dns_default(
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    if teacher.role != "dev":
        raise HTTPException(403, "DNS diagnostics require developer access")
    return DataResponse(data=configuration_response(await current_ios_dns(session)))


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
    if body.ios_dns_config is not None and teacher.role != "dev":
        raise HTTPException(403, "DNS overrides require developer access")
    await _get_owned_student(body.student_id, teacher, session)

    dns_snapshot = None
    dns_source = None
    if body.target_platform == "ios":
        config = (
            body.ios_dns_config
            if body.ios_dns_config is not None
            else await current_ios_dns(session)
        )
        dns_snapshot = snapshot_ios_dns(config).model_dump(mode="json")
        dns_source = "custom" if body.ios_dns_config is not None else "default"

    token = EnrollmentToken(
        token=secrets.token_urlsafe(16),
        target_platform=body.target_platform,
        ios_dns_config=dns_snapshot,
        ios_dns_source=dns_source,
        student_id=body.student_id,
        created_by=teacher.id,
        created_at=datetime.now(UTC),
        expires_at=datetime.now(UTC) + timedelta(minutes=body.expires_in_minutes),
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
        details={
            "student_id": str(body.student_id),
            "target_platform": body.target_platform,
            "ios_dns_source": dns_source,
            "ios_dns_config": dns_snapshot,
        },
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


async def _get_owned_token(
    token_id: uuid.UUID,
    teacher: User,
    session: AsyncSession,
) -> EnrollmentToken:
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
    return enrollment


@router.get("/tokens/{token_id}", response_model=DataResponse[EnrollmentTokenRead])
@limiter.limit("100/minute")
async def get_token(
    request: Request,
    token_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[EnrollmentTokenRead]:
    try:
        enrollment = await _get_owned_token(token_id, teacher, session)
    except HTTPException as exc:
        # Detail reads must not reveal whether another teacher's token exists.
        if exc.status_code == status.HTTP_403_FORBIDDEN:
            raise HTTPException(status_code=404, detail="Token not found") from exc
        raise
    return DataResponse(data=EnrollmentTokenRead.model_validate(enrollment))


@router.delete("/tokens/{token_id}", response_model=DataResponse[dict])
@limiter.limit("100/minute")
async def delete_token(
    request: Request,
    token_id: uuid.UUID,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[dict]:
    enrollment = await _get_owned_token(token_id, teacher, session)

    await session.delete(enrollment)
    await session.commit()
    logger.info("Teacher %s deleted enrollment token %s", teacher.id, token_id)
    return DataResponse(data={})
