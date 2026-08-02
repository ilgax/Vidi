import asyncio
import logging
import uuid

from fastapi import (
    APIRouter,
    Query,
    WebSocket,
    WebSocketDisconnect,
    WebSocketException,
    status,
)
from sqlalchemy import select

from app.config import settings
from app.core.security import verify_token
from app.core.ws_manager import manager
from app.database import async_session_factory
from app.models.user import User

logger = logging.getLogger(__name__)

router = APIRouter(tags=["ws"])

_PING_INTERVAL = 30  # seconds


def is_websocket_user_authorized(user: User | None, payload: dict) -> bool:
    return bool(
        user is not None
        and user.is_active
        and user.role in ("teacher", "dev")
        and payload.get("ver") == user.auth_version
    )


@router.websocket("/api/ws")
async def websocket_endpoint(
    ws: WebSocket,
    token: str = Query(...),
) -> None:
    """WebSocket endpoint for real-time teacher updates.

    Authentication: pass the JWT as a ``?token=`` query parameter — WebSocket
    clients cannot set Authorization headers.

    Messages pushed by the server:
        { "type": "dns_log", "data": { ...DNSLogRead fields... } }
        { "type": "alert",   "data": { ...AlertRead fields... } }
    """
    # Reject Cross-Site WebSocket Hijacking: only accept the exact configured
    # browser origins; dev.ps1 supplies the localhost values for local runs.
    origin = (ws.headers.get("origin") or "").rstrip("/")
    allowed_origins = {
        o.strip().rstrip("/") for o in settings.CORS_ORIGINS.split(",") if o.strip()
    }
    if not allowed_origins:
        allowed_origins = {settings.RP_ORIGIN.rstrip("/")}
    if origin and allowed_origins and origin not in allowed_origins:
        raise WebSocketException(
            code=status.WS_1008_POLICY_VIOLATION, reason="Origin not allowed"
        )

    # Verify JWT before accepting the connection
    payload = verify_token(token)
    if payload is None:
        raise WebSocketException(
            code=status.WS_1008_POLICY_VIOLATION, reason="Invalid token"
        )

    try:
        teacher_id = uuid.UUID(payload.get("sub", ""))
    except (ValueError, AttributeError):
        raise WebSocketException(
            code=status.WS_1008_POLICY_VIOLATION, reason="Invalid token"
        )

    # Verify the user exists and is a teacher or dev
    async with async_session_factory() as session:
        result = await session.execute(select(User).where(User.id == teacher_id))
        user = result.scalar_one_or_none()

    if not is_websocket_user_authorized(user, payload):
        raise WebSocketException(
            code=status.WS_1008_POLICY_VIOLATION, reason="Forbidden"
        )

    await ws.accept()
    manager.connect(teacher_id, ws)
    logger.info("WS connected: teacher=%s", teacher_id)

    try:
        while True:
            try:
                await asyncio.wait_for(ws.receive_text(), timeout=_PING_INTERVAL)
            except TimeoutError:
                await ws.send_json({"type": "ping"})
    except WebSocketDisconnect:
        pass
    finally:
        manager.disconnect(teacher_id, ws)
        logger.info("WS disconnected: teacher=%s", teacher_id)
