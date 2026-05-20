from typing import Annotated

from fastapi import APIRouter, Depends, File, HTTPException, Request, UploadFile

from app.core.limiter import limiter
from app.core.permissions import require_teacher
from app.models.user import User
from app.schemas import DataResponse
from app.services.storage import upload_lock_image

router = APIRouter(prefix="/api/teacher", tags=["teacher-lock-image"])


@router.post("/lock-image", response_model=DataResponse[str])
@limiter.limit("5/minute")
async def upload_device_lock_image(
    request: Request,
    teacher: Annotated[User, Depends(require_teacher)],
    file: UploadFile = File(...),
) -> DataResponse[str]:
    if not file.content_type or not file.content_type.startswith("image/"):
        raise HTTPException(status_code=400, detail="File must be an image")

    url = await upload_lock_image(file.file, file.filename or "lock.png")
    if not url:
        raise HTTPException(status_code=500, detail="Failed to upload image")

    return DataResponse(data=url)
