import uuid

from fastapi import HTTPException, status
from sqlalchemy import func, select
from sqlalchemy.exc import IntegrityError
from sqlalchemy.ext.asyncio import AsyncSession

from app.models.user import User


LOGIN_NAME_CONSTRAINT = "uq_users_active_login_name"


def normalize_login_name(name: str) -> str:
    normalized = name.strip()
    if not normalized:
        raise HTTPException(
            status_code=status.HTTP_422_UNPROCESSABLE_ENTITY,
            detail="Login name must not be blank",
        )
    return normalized


async def ensure_login_name_available(
    session: AsyncSession,
    name: str,
    *,
    exclude_user_id: uuid.UUID | None = None,
) -> None:
    normalized = normalize_login_name(name).lower()

    statement = select(User.id).where(
        func.lower(User.name) == normalized,
        User.role.in_(("dev", "teacher")),
        User.is_active == True,  # noqa: E712
    )
    if exclude_user_id is not None:
        statement = statement.where(User.id != exclude_user_id)

    result = await session.execute(statement)
    if result.scalar_one_or_none() is not None:
        raise HTTPException(
            status_code=status.HTTP_409_CONFLICT,
            detail="An active login already uses that name",
        )


async def commit_login_identity(session: AsyncSession) -> None:
    """Commit a login-name mutation and translate uniqueness races to HTTP 409."""
    try:
        await session.commit()
    except IntegrityError as exc:
        await session.rollback()
        original = exc.orig
        constraint_name = getattr(original, "constraint_name", None)
        cause_constraint = getattr(
            getattr(original, "__cause__", None),
            "constraint_name",
            None,
        )
        if LOGIN_NAME_CONSTRAINT in str(exc) or LOGIN_NAME_CONSTRAINT in {
            constraint_name,
            cause_constraint,
        }:
            raise HTTPException(
                status_code=status.HTTP_409_CONFLICT,
                detail="An active login already uses that name",
            ) from exc
        raise
