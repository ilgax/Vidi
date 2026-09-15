import asyncio
import json
import logging
import uuid

from fastapi import (
    APIRouter,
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
) -> None:
    """WebSocket endpoint for real-time teacher updates.

    Authentication: the client sends a first-frame auth message
    ``{ "type": "auth", "token": "<jwt>" }`` after upgrade — matching the
    Go core contract. The token is never accepted as a query parameter so it
    cannot leak through proxy/access logs.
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

    # Auth via first in-band frame — never via query string.
    await ws.accept()
    token = await _read_auth_token(ws)
    if token is None:
        await ws.close(
            code=status.WS_1008_POLICY_VIOLATION, reason="Authentication required"
        )
        return

    # Verify JWT before accepting the connection
    payload = verify_token(token)
    if payload is None:
        await ws.close(code=status.WS_1008_POLICY_VIOLATION, reason="Invalid token")
        return

    try:
        teacher_id = uuid.UUID(payload.get("sub", ""))
    except (ValueError, AttributeError):
        await ws.close(code=status.WS_1008_POLICY_VIOLATION, reason="Invalid token")
        return

    # Verify the user exists and is a teacher or dev
    async with async_session_factory() as session:
        result = await session.execute(select(User).where(User.id == teacher_id))
        user = result.scalar_one_or_none()

    if user is None or not is_websocket_user_authorized(user, payload):
        await ws.close(code=status.WS_1008_POLICY_VIOLATION, reason="Forbidden")
        return

    ws.state.real_dev = user.role == "dev"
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


async def _read_auth_token(ws: WebSocket) -> str | None:
    """Read and validate the first-frame auth message (core-compatible).

    Non-protocol or empty frames return None so the caller can close with a
    policy violation. The first frame must arrive within a generous timeout;
    a client that sends nothing is treated as unauthenticated.
    """
    try:
        raw = await asyncio.wait_for(ws.receive_text(), timeout=15)
    except (TimeoutError, WebSocketDisconnect, RuntimeError):
        return None
    try:
        msg = json.loads(raw)
    except (ValueError, TypeError):
        return None
    token = msg.get("token") if isinstance(msg, dict) else None
    if msg.get("type") != "auth" or not isinstance(token, str) or not token:
        return None
    return token
