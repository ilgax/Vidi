import logging
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, Response, status
from fastapi.security import OAuth2PasswordRequestForm
from pydantic import BaseModel, Field
from sqlalchemy import delete, func, select, update
from sqlalchemy.dialects.postgresql import insert as pg_insert
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.login_identity import (
    commit_login_identity,
    ensure_login_name_available,
    normalize_login_name,
)
from app.core.permissions import get_current_user
from app.core.security import create_access_token, hash_password, verify_password
from app.database import get_session
from app.models.user import User
from app.models.user_fcm_token import UserFcmToken
from app.schemas import DataResponse
from app.schemas.token import TokenRead
from app.schemas.user import UserRead

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/auth", tags=["auth"])
_DUMMY_PASSWORD_HASH = hash_password("invalid-login-password")


@router.post("/login", response_model=TokenRead)
@limiter.limit("5/minute")
async def login(
    request: Request,
    form: Annotated[OAuth2PasswordRequestForm, Depends()],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> TokenRead:
    result = await session.execute(
        select(User).where(
            func.lower(User.name) == form.username.strip().lower(),
            User.role.in_(["dev", "teacher"]),
            User.is_active == True,
        )
    )
    user = result.scalar_one_or_none()

    candidate_hash = user.password_hash if user is not None else _DUMMY_PASSWORD_HASH
    password_valid = verify_password(form.password, candidate_hash)
    if user is None or not password_valid:
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Invalid name or password",
            headers={"WWW-Authenticate": "Bearer"},
        )

    token = create_access_token(
        subject=str(user.id),
        auth_version=user.auth_version,
    )
    logger.info("User %s logged in", user.id)
    return TokenRead(access_token=token)


@router.get("/me", response_model=DataResponse[UserRead])
@limiter.limit("60/minute")
async def me(
    request: Request,
    user: Annotated[User, Depends(get_current_user)],
) -> DataResponse[UserRead]:
    return DataResponse(data=UserRead.model_validate(user))


class AccountUpdate(BaseModel):
    current_password: str = Field(max_length=1024)
    new_name: str | None = None
    new_surname: str | None = None
    # Empty means unchanged; the bound matches teacher creation.
    new_password: str | None = Field(default=None, max_length=1024)


class FcmTokenUpdate(BaseModel):
    token: str = Field(min_length=1, max_length=4096)


@router.put("/account", response_model=DataResponse[UserRead])
@limiter.limit("20/minute")
async def update_account(
    request: Request,
    response: Response,
    body: AccountUpdate,
    user: Annotated[User, Depends(get_current_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[UserRead]:
    if user.role == "student":
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Students cannot edit account details",
        )

    if not verify_password(body.current_password, user.password_hash):
        raise HTTPException(
            status_code=status.HTTP_422_UNPROCESSABLE_ENTITY,
            detail="Current password is incorrect",
        )

    if body.new_name is not None:
        await ensure_login_name_available(
            session,
            body.new_name,
            exclude_user_id=user.id,
        )
        user.name = normalize_login_name(body.new_name)
    if body.new_surname is not None:
        user.surname = body.new_surname
    if body.new_password:
        user.password_hash = hash_password(body.new_password)
        user.auth_version += 1

    await commit_login_identity(session)
    await session.refresh(user)
    if body.new_password:
        # auth_version invalidates every previous session. Return a token only
        # on this successfully authenticated request, after the new version is
        # committed, so the current dashboard can continue without ever using
        # the revoked JWT again.
        response.headers["X-New-Token"] = create_access_token(
            subject=str(user.id),
            auth_version=user.auth_version,
        )
    logger.info("Account updated for user %s", user.id)
    return DataResponse(data=UserRead.model_validate(user))


# noinspection PyTypeChecker
@router.put("/fcm-token", response_model=DataResponse[None])
@limiter.limit("30/minute")
async def update_fcm_token(
    request: Request,
    body: FcmTokenUpdate,
    user: Annotated[User, Depends(get_current_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[None]:
    if user.role == "student":
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Students cannot register FCM tokens",
        )
    # Keep the legacy single-token column safe during a rolling deployment as
    # well: a shared browser token may have moved from another account.
    await session.execute(
        update(User)
        .where(User.fcm_token == body.token, User.id != user.id)
        .values(fcm_token=None)
    )
    await session.execute(
        pg_insert(UserFcmToken)
        .values(user_id=user.id, token=body.token, last_seen_at=func.now())
        .on_conflict_do_update(
            index_elements=[UserFcmToken.token],
            set_={"user_id": user.id, "last_seen_at": func.now()},
        )
    )
    # Keep the legacy column populated during the rollout; Core uses it as a
    # compatibility fallback while also reading the per-device table.
    user.fcm_token = body.token
    await session.commit()
    logger.info("FCM token registered for user %s", user.id)
    return DataResponse(data=None)


@router.delete("/fcm-token", response_model=DataResponse[None])
@limiter.limit("30/minute")
async def unregister_fcm_token(
    request: Request,
    body: FcmTokenUpdate,
    user: Annotated[User, Depends(get_current_user)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[None]:
    if user.role == "student":
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Students cannot unregister FCM tokens",
        )
    # Scope deletion by both the authenticated owner and the exact token. A
    # logout from account A can therefore never delete account B's token if a
    # shared browser has already changed accounts.
    await session.execute(
        delete(UserFcmToken).where(
            UserFcmToken.user_id == user.id,
            UserFcmToken.token == body.token,
        )
    )
    if user.fcm_token == body.token:
        user.fcm_token = None
    await session.commit()
    logger.info("FCM token unregistered for user %s", user.id)
    return DataResponse(data=None)
