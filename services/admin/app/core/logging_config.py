"""
Structured JSON logging configuration for Vidi.

Every log line is a JSON object with at minimum:
  {"timestamp": "...", "level": "INFO", "logger": "vidi.access", "event": "..."}

Correlation: middleware injects X-Request-ID and adds it to the log context.
"""

import json
import logging
import sys
import uuid
from datetime import UTC, datetime
from typing import Any


class JSONFormatter(logging.Formatter):
    """Emit log records as JSON with correlation-aware context."""

    def format(self, record: logging.LogRecord) -> str:
        payload: dict[str, Any] = {
            "timestamp": datetime.now(UTC).isoformat(),
            "level": record.levelname,
            "logger": record.name,
            "event": record.getMessage(),
            "service": "admin",
        }

        if hasattr(record, "request_id"):
            payload["request_id"] = record.request_id
        for key in (
            "device_id",
            "student_id",
            "event_type",
            "message_id",
            "command_uuid",
            "enrollment_token_id",
            "incident_id",
        ):
            if hasattr(record, key):
                payload[key] = getattr(record, key)
        if hasattr(record, "duration_ms"):
            payload["duration_ms"] = round(record.duration_ms, 2)
        if hasattr(record, "method"):
            payload["method"] = record.method
        if hasattr(record, "path"):
            payload["path"] = record.path
        if hasattr(record, "status_code"):
            payload["status_code"] = record.status_code

        if record.exc_info and record.exc_info[1]:
            payload["error"] = str(record.exc_info[1])

        return json.dumps(payload, default=str)


def setup_logging() -> None:
    handler = logging.StreamHandler(sys.stdout)
    handler.setFormatter(JSONFormatter())
    root = logging.getLogger()
    root.handlers.clear()
    root.addHandler(handler)
    root.setLevel(logging.INFO)


class RequestIDMiddleware:
    """Inject X-Request-ID into every response and attach it to log records."""

    async def __call__(self, scope, receive, send):
        if scope["type"] != "http":
            return

        request_id = str(uuid.uuid4())

        async def send_with_id(message):
            if message["type"] == "http.response.start":
                headers = dict(message.get("headers", []))
                headers[b"x-request-id"] = request_id.encode()
                message["headers"] = list(headers.items())
            await send(message)

        # Use ASGI middleware directly so request_id is available before
        # AccessLogMiddleware runs
        await self._app(scope, receive, send_with_id)
