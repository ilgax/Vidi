from typing import Annotated

from fastapi import APIRouter, Depends, File, HTTPException, Request, UploadFile, status

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.models.user import User
from app.schemas import DataResponse
from app.services.storage import (
    LockImageStorageNotConfiguredError,
    LockImageUploadError,
    LockImageValidationError,
    upload_lock_image,
)

router = APIRouter(prefix="/api/teacher", tags=["teacher-lock-image"])


@router.post("/lock-image", response_model=DataResponse[str])
@limiter.limit("5/minute")
async def upload_device_lock_image(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    file: Annotated[UploadFile, File()],
) -> DataResponse[str]:
    try:
        url = await upload_lock_image(file.file, file.filename)
    except LockImageValidationError as exc:
        raise HTTPException(
            status_code=status.HTTP_400_BAD_REQUEST,
            detail="File must be a supported image no larger than 5 MiB",
        ) from exc
    except LockImageStorageNotConfiguredError as exc:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="Lock-image storage is not configured",
        ) from exc
    except LockImageUploadError as exc:
        raise HTTPException(
            status_code=status.HTTP_502_BAD_GATEWAY,
            detail="Lock image could not be stored",
        ) from exc

    return DataResponse(data=url)
