import logging
from typing import Annotated

from fastapi import APIRouter, Depends, HTTPException, status
from fastapi.security import OAuth2PasswordRequestForm
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.permissions import get_current_user
from app.core.security import create_access_token, verify_password
from app.database import get_session
from app.models.user import User
from app.schemas import DataResponse
from app.schemas.token import TokenRead
from app.schemas.user import UserRead


logger = logging.getLogger(__name__)

router = APIRouter(prefix="/api/auth", tags=["auth"])


@router.post("/login", response_model=TokenRead)
async def login(
    form: Annotated[OAuth2PasswordRequestForm, Depends()],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> TokenRead:
    result = await session.execute(
        select(User).where(User.email == form.username, User.is_active == True)  # noqa: E712
    )
    user = result.scalar_one_or_none()

    if user is None or not verify_password(form.password, user.password_hash):
        raise HTTPException(
            status_code=status.HTTP_401_UNAUTHORIZED,
            detail="Invalid email or password",
            headers={"WWW-Authenticate": "Bearer"},
        )

    token = create_access_token(subject=str(user.id))
    logger.info("User %s logged in", user.id)
    return TokenRead(access_token=token)


@router.get("/me", response_model=DataResponse[UserRead])
async def me(
    user: Annotated[User, Depends(get_current_user)],
) -> DataResponse[UserRead]:
    return DataResponse(data=UserRead.model_validate(user))
