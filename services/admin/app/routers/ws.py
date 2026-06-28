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
    # Reject Cross-Site WebSocket Hijacking: only accept origins from the
    # configured panel (or localhost for local development).
    origin = (ws.headers.get("origin") or "").rstrip("/")
    allowed_origins = {
        o.rstrip("/") for o in (settings.RP_ORIGIN, "http://localhost:5173") if o
    }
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

    if user is None or user.role not in ("teacher", "dev"):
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
            except asyncio.TimeoutError:
                await ws.send_json({"type": "ping"})
    except WebSocketDisconnect:
        pass
    finally:
        manager.disconnect(teacher_id, ws)
        logger.info("WS disconnected: teacher=%s", teacher_id)
