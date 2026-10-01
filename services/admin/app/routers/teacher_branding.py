from datetime import datetime
from typing import Annotated, Literal

from fastapi import APIRouter, Depends, File, HTTPException, Request, UploadFile, status
from pydantic import BaseModel
from sqlalchemy import select
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.audit import audit
from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.database import get_session
from app.models.teacher_branding import TeacherBranding
from app.models.user import User
from app.schemas import DataResponse
from app.services.storage import (
    CLOUDINARY_BRANDING_IMAGE_NAMESPACE,
    LockImageStorageNotConfiguredError,
    LockImageUploadError,
    LockImageValidationError,
    upload_lock_image,
)

router = APIRouter(prefix="/api/teacher", tags=["teacher-branding"])

BrandingImageKind = Literal["home-image", "lock-image", "app-block-image"]

_COLUMNS: dict[str, str] = {
    "home-image": "home_image_url",
    "lock-image": "lock_image_url",
    "app-block-image": "app_block_image_url",
}


class BrandingRead(BaseModel):
    home_image_url: str | None = None
    lock_image_url: str | None = None
    app_block_image_url: str | None = None
    updated_at: datetime | None = None


def _require_branding_owner(teacher: User) -> None:
    # Branding follows a teacher's students. A developer edits it by
    # impersonating that teacher, never on the developer account itself.
    if teacher.role != "teacher":
        raise HTTPException(
            status_code=status.HTTP_403_FORBIDDEN,
            detail="Branding belongs to teacher accounts",
        )


def _read(branding: TeacherBranding | None) -> BrandingRead:
    if branding is None:
        return BrandingRead()
    return BrandingRead(
        home_image_url=branding.home_image_url,
        lock_image_url=branding.lock_image_url,
        app_block_image_url=branding.app_block_image_url,
        updated_at=branding.updated_at,
    )


async def _get_branding(
    teacher: User, session: AsyncSession, *, for_update: bool = False
) -> TeacherBranding | None:
    query = select(TeacherBranding).where(TeacherBranding.teacher_id == teacher.id)
    if for_update:
        query = query.with_for_update()
    return (await session.execute(query)).scalar_one_or_none()


async def _set_image(
    teacher: User, session: AsyncSession, kind: BrandingImageKind, url: str | None
) -> BrandingRead:
    branding = await _get_branding(teacher, session, for_update=True)
    if branding is None:
        if url is None:
            return BrandingRead()
        branding = TeacherBranding(teacher_id=teacher.id)
        session.add(branding)
    setattr(branding, _COLUMNS[kind], url)
    await session.commit()
    await session.refresh(branding)
    await audit(
        session,
        actor=teacher,
        action="teacher.branding.update" if url else "teacher.branding.reset",
        target_type="teacher",
        target_id=str(teacher.id),
        details={"image": kind},
    )
    return _read(branding)


@router.get("/branding", response_model=DataResponse[BrandingRead])
async def get_branding(
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[BrandingRead]:
    _require_branding_owner(teacher)
    return DataResponse(data=_read(await _get_branding(teacher, session)))


@router.post("/branding/{kind}", response_model=DataResponse[BrandingRead])
@limiter.limit("5/minute")
async def upload_branding_image(
    request: Request,
    kind: BrandingImageKind,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
    file: Annotated[UploadFile, File()],
) -> DataResponse[BrandingRead]:
    _require_branding_owner(teacher)
    try:
        url = await upload_lock_image(
            file.file,
            file.filename,
            namespace=CLOUDINARY_BRANDING_IMAGE_NAMESPACE,
        )
    except LockImageValidationError as exc:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="File must be a supported image no larger than 5 MiB",
        ) from exc
    except LockImageStorageNotConfiguredError as exc:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="Image storage is not configured",
        ) from exc
    except LockImageUploadError as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail="Image could not be stored",
        ) from exc

    return DataResponse(data=await _set_image(teacher, session, kind, url))


@router.delete("/branding/{kind}", response_model=DataResponse[BrandingRead])
async def reset_branding_image(
    kind: BrandingImageKind,
    teacher: Annotated[User, Depends(require_teacher)],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> DataResponse[BrandingRead]:
    _require_branding_owner(teacher)
    return DataResponse(data=await _set_image(teacher, session, kind, None))
