"""Opaque panel references preserve device navigation without revealing PKs."""

import hashlib
import json
import re

from sqlalchemy import text
from starlette.middleware.base import BaseHTTPMiddleware
from starlette.responses import Response

from app.database import async_session_factory

UUID_PATTERN = re.compile(
    r"[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
)
PANEL_PATTERN = re.compile(r"dvc_[0-9a-f]{32}")
PRIVATE_KEYS = {
    "dns_credential_hash",
    "dns_credential_nonce",
    "dns_credential_created_at",
    "dns_credential_last_used_at",
    "udid",
    "pre_device_id",
    "push_token",
    "message_id",
    "command_uuid",
    "enrollment_id",
}


def scrub(value):
    if isinstance(value, dict):
        return {
            key: "req_"
            + hashlib.sha256(("vidi-panel-request:" + item).encode()).hexdigest()[:32]
            if key == "request_id" and isinstance(item, str) and item
            else scrub(item)
            for key, item in value.items()
            if key not in PRIVATE_KEYS
        }
    if isinstance(value, list):
        return [scrub(item) for item in value]
    return value


async def panel_response(value):
    value = scrub(value)
    ids = set()

    def collect(item):
        if isinstance(item, dict):
            for key, child in item.items():
                if (
                    (
                        key == "device_id"
                        or key == "id"
                        and ("platform" in item or item.get("status") == "removed")
                    )
                    and isinstance(child, str)
                    and UUID_PATTERN.fullmatch(child)
                ):
                    ids.add(child)
                collect(child)
        elif isinstance(item, list):
            for child in item:
                collect(child)

    collect(value)
    references = {}
    if ids:
        async with async_session_factory() as session:
            rows = (
                await session.execute(
                    text(
                        "SELECT id,panel_ref FROM devices WHERE id=ANY(CAST(:ids AS uuid[]))"
                    ),
                    {"ids": list(ids)},
                )
            ).all()
        for device, ref in rows:
            references[str(device)] = "dvc_" + ref.hex

    def replace(item):
        if isinstance(item, dict):
            for key, child in item.items():
                if (
                    (
                        key == "device_id"
                        or key == "id"
                        and ("platform" in item or item.get("status") == "removed")
                    )
                    and isinstance(child, str)
                    and UUID_PATTERN.fullmatch(child)
                ):
                    if child.lower() in references:
                        item[key] = references[child.lower()]
                    elif key == "device_id" or "enrolled_at" in item:
                        item[key] = None
                else:
                    replace(child)
        elif isinstance(item, list):
            for child in item:
                replace(child)

    replace(value)
    return value


class DevicePrivacyMiddleware(BaseHTTPMiddleware):
    async def dispatch(self, request, call_next):
        if not request.url.path.startswith("/api/teacher/"):
            return await call_next(request)
        # Resolve only route/query references here. Teacher mutations in Admin
        # use student IDs; device mutation bodies belong to Core.
        raw = (
            request.scope["path"] + "?" + request.scope["query_string"].decode("ascii")
        )
        refs = list(set(PANEL_PATTERN.findall(raw)))
        if refs:
            async with async_session_factory() as session:
                rows = (
                    await session.execute(
                        text(
                            "SELECT id,panel_ref FROM devices WHERE panel_ref=ANY(CAST(:refs AS uuid[]))"
                        ),
                        {"refs": [ref[4:] for ref in refs]},
                    )
                ).all()
            for device, ref in rows:
                raw = raw.replace("dvc_" + ref.hex, str(device))
            path, query = raw.split("?", 1)
            request.scope["path"] = path
            request.scope["raw_path"] = path.encode()
            request.scope["query_string"] = query.encode()
        response = await call_next(request)
        actor = getattr(request.state, "auth_user", None)
        real_dev = (
            actor and actor.role == "dev" and "x-impersonate" not in request.headers
        )
        if real_dev:
            return response
        if "x-request-id" in response.headers:
            del response.headers["x-request-id"]
        if "application/json" not in response.headers.get("content-type", ""):
            return response
        chunks = [chunk async for chunk in response.body_iterator]
        result = await panel_response(json.loads(b"".join(chunks)))
        headers = dict(response.headers)
        headers.pop("content-length", None)
        return Response(
            json.dumps(result),
            status_code=response.status_code,
            headers=headers,
            background=response.background,
        )
