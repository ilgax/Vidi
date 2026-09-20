import logging
import uuid
from typing import Annotated

from fastapi import Depends, Header, HTTPException, Request, status
from fastapi.security import OAuth2PasswordBearer
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.security import verify_token
from app.database import get_session
from app.models.device import Device
from app.models.user import User

logger = logging.getLogger(__name__)

oauth2_scheme = OAuth2PasswordBearer(tokenUrl="/api/auth/login")

_CREDENTIALS_EXCEPTION = HTTPException(
    status_code=status.HTTP_401_UNAUTHORIZED,
    detail="Could not validate credentials",
    headers={"WWW-Authenticate": "Bearer"},
)


async def get_current_user(
    request: Request,
    token: Annotated[str, Depends(oauth2_scheme)],
    session: Annotated[AsyncSession, Depends(get_session)],
    x_impersonate: Annotated[str | None, Header()] = None,
) -> User:
    payload = verify_token(token)
    if payload is None:
        raise _CREDENTIALS_EXCEPTION

    try:
        user_id = uuid.UUID(payload["sub"])
    except (ValueError, TypeError, KeyError):
        raise _CREDENTIALS_EXCEPTION

    result = await session.execute(
        select(User).where(User.id == user_id, User.is_active == True)
    )
    user = result.scalar_one_or_none()
    if user is None or payload.get("ver") != user.auth_version:
        raise _CREDENTIALS_EXCEPTION

    if user.role == "teacher":
        from app.core.student_transfer import lock_teacher_ownership

        await lock_teacher_ownership(session, user.id)

    request.state.auth_user = user

    if x_impersonate is not None:
        if user.role != "dev":
            raise HTTPException(
                status_code=status.HTTP_403_FORBIDDEN,
                detail="Only dev accounts can impersonate",
            )
        try:
            impersonate_id = uuid.UUID(x_impersonate)
        except ValueError:
            raise HTTPException(
                status_code=status.HTTP_400_BAD_REQUEST,
                detail="X-Impersonate must be a valid UUID",
            )
        result = await session.execute(
            select(User).where(User.id == impersonate_id, User.is_active == True)
        )
        target = result.scalar_one_or_none()
        if target is None:
            raise HTTPException(
                status_code=status.HTTP_404_NOT_FOUND,
                detail="User to impersonate not found",
            )
        if target.role != "teacher":
            raise HTTPException(
                status_code=status.HTTP_403_FORBIDDEN,
                detail="Only teachers can be impersonated",
            )
        if target.role == "teacher":
            from app.core.student_transfer import lock_teacher_ownership

            await lock_teacher_ownership(session, target.id)
        logger.warning("Dev %s impersonating user %s", user.id, impersonate_id)
        await audit(
            session,
            actor=user,
            action="dev.impersonate",
            target_type="user",
            target_id=str(impersonate_id),
            details={"impersonated_role": target.role},
        )
        await session.commit()
        if target.role == "teacher":
            await lock_teacher_ownership(session, target.id)
        return target

    return user


async def require_teacher(
    user: Annotated[User, Depends(get_current_user)],
) -> User:
    if user.role not in ("teacher", "dev"):
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Teacher access required",
        )
    return user


async def require_dev(
    user: Annotated[User, Depends(get_current_user)],
) -> User:
    if user.role != "dev":
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Dev access required",
        )
    return user


def assert_student_owned_by_teacher(student: User, teacher: User) -> None:
    """Raise 403 if this student does not belong to this teacher. Dev bypasses."""
    if teacher.role == "dev":
        return
    if student.created_by != teacher.id:
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Access denied",
        )


async def assert_device_owned_by_teacher(
    device: Device,
    teacher: User,
    session: AsyncSession,
) -> None:
    """Raise 403 if this device's student does not belong to this teacher. Dev bypasses."""
    if teacher.role == "dev":
        return
    result = await session.execute(select(User).where(User.id == device.student_id))
    student = result.scalar_one_or_none()
    if student is None or student.created_by != teacher.id:
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Access denied",
        )
