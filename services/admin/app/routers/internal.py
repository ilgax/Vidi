import logging
from typing import Annotated

from fastapi import APIRouter, Depends, Request
from pydantic import BaseModel
from sqlalchemy.ext.asyncio import AsyncSession

from app.database import get_session

logger = logging.getLogger(__name__)

router = APIRouter(prefix="/internal", tags=["internal"])


class FcmRequest(BaseModel):
    token: str
    notification: dict | None = None
    data: dict | None = None


@router.post("/fcm")
async def send_fcm(
    request: Request,
    body: Annotated[FcmRequest, Depends()],
    session: Annotated[AsyncSession, Depends(get_session)],
) -> dict:
    """Called by Go core to send FCM pushes.

    If ``notification`` is set, sends a visible push with title/body.
    If ``data`` is set without notification, sends a silent data-only push.
    Used for Android pokes + high-score alerts.
    """
    from app.services.fcm import send_push, send_silent_push

    if body.notification:
        title = body.notification.get("title", "")
        body_text = body.notification.get("body", "")
        await send_push(body.token, title, body_text)
    elif body.data:
        await send_silent_push(body.token, body.data)

    return {"ok": True}
