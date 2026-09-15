"""WebSocket connection manager.

Tracks active connections per teacher UUID. Broadcasts JSON messages to all
connections belonging to a given teacher. Connections are cleaned up
automatically when the client disconnects.
"""

import logging
import uuid
from collections import defaultdict

from fastapi import WebSocket, WebSocketDisconnect

logger = logging.getLogger(__name__)


class ConnectionManager:
    def __init__(self) -> None:
        # teacher_id → list of active WebSocket connections
        self._connections: dict[uuid.UUID, list[WebSocket]] = defaultdict(list)

    def connect(self, teacher_id: uuid.UUID, ws: WebSocket) -> None:
        self._connections[teacher_id].append(ws)
        logger.debug(
            "WS connect: teacher=%s total=%d",
            teacher_id,
            len(self._connections[teacher_id]),
        )

    def disconnect(self, teacher_id: uuid.UUID, ws: WebSocket) -> None:
        conns = self._connections[teacher_id]
        try:
            conns.remove(ws)
        except ValueError:
            pass
        if not conns:
            del self._connections[teacher_id]
        logger.debug("WS disconnect: teacher=%s", teacher_id)

    async def broadcast(self, teacher_id: uuid.UUID, message: dict) -> None:
        """Send a JSON message to all connections for this teacher.

        Dead connections are removed silently.
        """
        conns = list(self._connections.get(teacher_id, []))
        if not conns:
            return

        dead: list[WebSocket] = []
        from app.core.device_privacy import panel_response

        teacher_message = None
        for ws in conns:
            try:
                if getattr(ws.state, "real_dev", False):
                    await ws.send_json(message)
                else:
                    if teacher_message is None:
                        teacher_message = await panel_response(message)
                    await ws.send_json(teacher_message)
            except (RuntimeError, WebSocketDisconnect):
                dead.append(ws)

        for ws in dead:
            self.disconnect(teacher_id, ws)


# Module-level singleton — imported by routers that need to broadcast.
manager = ConnectionManager()
