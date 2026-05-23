import logging
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, Request, status
from fastapi.security import OAuth2PasswordRequestForm
from pydantic import BaseModel
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.limiter import limiter
from app.core.permissions import get_current_user
from app.core.security import create_access_token, hash_password, verify_password
from app.database import get_session
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.token import TokenRead
from app.schemas.user import UserRead


logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/auth", tags=["auth"])


@router.post("/login", response_model=TokenRead)
@limiter.limit("5/minute")
async def login(
    request: Request,
    form: Annotated[OAuth2PasswordRequestForm, Depends()],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> TokenRead:
    result = await session.execute(
        select(User).where(
            User.name == form.username,
            User.role.in_(["dev", "teacher"]),
            User.is_active == True,  # noqa: E712
        )
    )
    user = result.scalar_one_or_none()

    if user is None or not verify_password(form.password, user.password_hash):
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Invalid name or password",
            headers={"WWW-Authenticate": "Bearer"},
        )

    token = create_access_token(subject=str(user.id))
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
    current_password: str
    new_name: str | None = None
    new_surname: str | None = None
    new_password: str | None = None


class FcmTokenUpdate(BaseModel):
    token: str


@router.put("/account", response_model=DataResponse[UserRead])
@limiter.limit("20/minute")
async def update_account(
    request: Request,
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
        user.name = body.new_name
    if body.new_surname is not None:
        user.surname = body.new_surname
    if body.new_password:
        user.password_hash = hash_password(body.new_password)

    await session.commit()
    await session.refresh(user)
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
    user.fcm_token = body.token
    await session.commit()
    logger.info("FCM token registered for user %s", user.id)
    return DataResponse(data=None)
