import asyncio
import contextlib
import logging
import os
import time
import uuid
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager

import httpx
import sentry_sdk
from asyncpg import PostgresError
from fastapi import FastAPI, HTTPException, Request, status
from fastapi.exceptions import RequestValidationError
from fastapi.middleware.cors import CORSMiddleware
from fastapi.responses import JSONResponse
from sentry_sdk.integrations.logging import LoggingIntegration
from slowapi import _rate_limit_exceeded_handler as rate_limit_handler
from slowapi.errors import RateLimitExceeded
from sqlalchemy import select, text
from sqlalchemy.exc import SQLAlchemyError
from starlette.middleware.base import BaseHTTPMiddleware
from starlette.types import ASGIApp, Receive, Scope, Send

from app.config import settings
from app.core import runtime_settings
from app.core.device_privacy import DevicePrivacyMiddleware
from app.core.limiter import limiter
from app.core.security import hash_password
from app.database import async_session_factory, engine
from app.models.audit_event import AuditEvent
from app.models.user import User
from app.routers import (
    auth,
    dev,
    dev_backups,
    dev_blackbox,
    dev_transfers,
    passkey,
    teacher_activity,
    teacher_branding,
    teacher_dns,
    teacher_domain_icons,
    teacher_lock_image,
    teacher_media,
    teacher_schedules,
    teacher_student_groups,
    teacher_students,
    teacher_tokens,
)
from app.schemas import DataResponse

logger = logging.getLogger(__name__)

def _init_sentry(environment: str, traces_sample_rate: float) -> None:
    sentry_sdk.init(
        dsn=os.environ.get("SENTRY_DSN"),
        environment=environment,
        send_default_pii=False,
        traces_sample_rate=traces_sample_rate,
        enable_logs=True,
        integrations=[
            LoggingIntegration(
                sentry_logs_level=logging.INFO,
                level=logging.INFO,
                event_level=logging.ERROR,
            ),
        ],
    )


_sentry_options = (
    os.environ.get("SENTRY_ENVIRONMENT", "development"),
    float(os.environ.get("SENTRY_TRACES_SAMPLE_RATE", "0.1")),
)
_init_sentry(*_sentry_options)

if os.environ.get("SENTRY_DSN"):
    logger.info("Sentry enabled: environment=%s", _sentry_options[0])
else:
    logger.info("Sentry disabled: SENTRY_DSN not set")


def _apply_saved_sentry_settings() -> None:
    """Sentry starts before the database is reachable; apply saved values now."""
    options = (
        runtime_settings.get("SENTRY_ENVIRONMENT")
        if runtime_settings.source("SENTRY_ENVIRONMENT") != "default"
        else _sentry_options[0],
        runtime_settings.get("SENTRY_TRACES_SAMPLE_RATE"),
    )
    if os.environ.get("SENTRY_DSN") and options != _sentry_options:
        _init_sentry(*options)
        logger.info("Sentry settings applied: environment=%s", options[0])


access_logger = logging.getLogger("vidi.access")


class RequestIDMiddleware:
    """Inject X-Request-ID into every response and attach it to log context."""

    def __init__(self, app: ASGIApp) -> None:
        self._app = app

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if scope["type"] != "http":
            await self._app(scope, receive, send)
            return

        request_id = str(uuid.uuid4())
        scope["request_id"] = request_id

        async def send_with_id(message):
            if message["type"] == "http.response.start":
                # Keep repeated headers (Set-Cookie, Vary); replace only ours.
                message["headers"] = [
                    (name, value)
                    for name, value in message.get("headers", [])
                    if name.lower() != b"x-request-id"
                ] + [(b"x-request-id", request_id.encode())]
            await send(message)

        await self._app(scope, receive, send_with_id)


class AccessLogMiddleware(BaseHTTPMiddleware):
    """Log requests and persist successful teacher-side mutations."""

    async def dispatch(self, request: Request, call_next):
        start = time.monotonic()
        response = await call_next(request)
        duration_ms = (time.monotonic() - start) * 1000

        auth = request.headers.get("authorization", "")
        auth_user = getattr(request.state, "auth_user", None)
        if auth.startswith("Bearer ") and auth_user is not None:
            from app.core.security import maybe_refresh_token

            new_token = maybe_refresh_token(
                auth[7:],
                expected_auth_version=auth_user.auth_version,
            )
            if new_token:
                response.headers["X-New-Token"] = new_token

        if (
            request.url.path.startswith("/api/teacher/")
            and request.method in {"POST", "PUT", "PATCH", "DELETE"}
            and response.status_code < 400
            and auth_user is not None
            and auth_user.role in {"teacher", "dev"}
        ):
            try:
                async with async_session_factory() as audit_session:
                    audit_session.add(
                        AuditEvent(
                            actor_id=str(auth_user.id),
                            actor_role=auth_user.role,
                            action=f"teacher.http.{request.method.lower()}",
                            target_type="teacher_api",
                            target_id=request.url.path,
                        )
                    )
                    await audit_session.commit()
            except Exception:
                logger.exception(
                    "Teacher mutation audit failed: %s %s",
                    request.method,
                    request.url.path,
                )

        record = logging.LogRecord(
            name="vidi.access",
            level=logging.INFO,
            pathname="",
            lineno=0,
            msg=f"{request.method} {request.url.path}",
            args=(),
            exc_info=None,
        )
        record.method = request.method
        record.path = request.url.path
        record.status_code = response.status_code
        record.duration_ms = duration_ms
        req_id = request.scope.get("request_id")
        if req_id:
            record.request_id = req_id
        record.event_type = "http.completed"
        for key in ("device_id", "student_id"):
            if key in request.path_params:
                setattr(record, key, str(request.path_params[key]))

        access_logger.handle(record)
        return response


async def _seed_dev_account() -> User:
    async with async_session_factory() as session:
        result = await session.execute(select(User).where(User.role == "dev"))
        existing: User | None = result.scalar_one_or_none()
        if existing is not None:
            # DEV_PASSWORD bootstraps a new installation. Account changes and
            # session revocations in the dashboard must survive process restarts.
            return existing

        dev_user = User(
            name="dev",
            password_hash=hash_password(settings.DEV_PASSWORD),
            role="dev",
        )
        session.add(dev_user)
        await session.flush()
        dev_user.created_by = dev_user.id
        await session.commit()
        logger.info("Dev account created")
        return dev_user


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    from app.core.logging_config import setup_logging

    setup_logging()
    logger.info("Backend starting up")
    await _seed_dev_account()
    try:
        await runtime_settings.refresh(async_session_factory)
    except Exception:  # noqa: BLE001 -- .env values still apply without the DB row.
        logger.warning("Saved server settings unavailable; using .env values")
    _apply_saved_sentry_settings()
    from app.services.media_categories import SearchConfig, run_forever

    tasks = [
        asyncio.create_task(runtime_settings.refresh_forever(async_session_factory)),
        asyncio.create_task(
            run_forever(
                async_session_factory,
                settings.GEMINI_API_KEY,
                lambda: (
                    runtime_settings.get("MEDIA_CATEGORY_MODEL"),
                    runtime_settings.get("MEDIA_CATEGORY_RPM"),
                ),
                lambda: SearchConfig(
                    runtime_settings.get("MEDIA_CATEGORY_SEARCH_MODEL"),
                    runtime_settings.get("MEDIA_CATEGORY_SEARCH_BELOW"),
                    runtime_settings.get("MEDIA_CATEGORY_SEARCHES_PER_DAY"),
                ),
            )
        ),
    ]
    yield
    for task in tasks:
        task.cancel()
    for task in tasks:
        with contextlib.suppress(asyncio.CancelledError):
            await task
    await engine.dispose()
    logger.info("Backend shutting down")


app = FastAPI(
    title="Vidi",
    description="Student device monitoring platform",
    version="0.5.0",
    docs_url="/api/docs",
    redoc_url="/api/redoc",
    openapi_url="/api/openapi.json",
    lifespan=lifespan,
)

app.state.limiter = limiter
app.add_exception_handler(RateLimitExceeded, rate_limit_handler)  # type: ignore[arg-type]


async def validation_exception_handler(
    request: Request, exc: RequestValidationError
) -> JSONResponse:
    return JSONResponse(
        status_code=422,
        content={"detail": str(exc.errors())},
    )


async def global_exception_handler(request: Request, exc: Exception) -> JSONResponse:
    logger.exception("Unhandled exception on %s %s", request.method, request.url.path)
    return JSONResponse(
        status_code=500,
        content={"detail": "Internal server error"},
    )


app.add_exception_handler(RequestValidationError, validation_exception_handler)  # type: ignore[arg-type]
app.add_exception_handler(Exception, global_exception_handler)  # type: ignore[arg-type]

app.add_middleware(RequestIDMiddleware)
app.add_middleware(AccessLogMiddleware)
app.add_middleware(DevicePrivacyMiddleware)

app.add_middleware(
    CORSMiddleware,
    allow_origins=[
        origin.strip().rstrip("/")
        for origin in settings.CORS_ORIGINS.split(",")
        if origin.strip()
    ]
    or [settings.RP_ORIGIN.rstrip("/")],
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
    # Personalized-origin dashboards call the canonical API cross-origin and
    # read the sliding-session header, so it must be explicitly exposed.
    expose_headers=["X-New-Token"],
)

app.include_router(auth.router)
app.include_router(passkey.router)
app.include_router(dev.router)
app.include_router(dev_backups.router)
app.include_router(dev_blackbox.router)
app.include_router(dev_transfers.router)
app.include_router(teacher_students.router)
app.include_router(teacher_student_groups.router)
app.include_router(teacher_tokens.router)
app.include_router(teacher_activity.router)
app.include_router(teacher_dns.router)
app.include_router(teacher_media.router)
app.include_router(teacher_domain_icons.router)
app.include_router(teacher_schedules.router)
app.include_router(teacher_lock_image.router)
app.include_router(teacher_branding.router)


async def _database_ok() -> bool:
    try:
        async with async_session_factory() as session:
            await session.execute(text("SELECT 1"))
        return True
    except (OSError, PostgresError, SQLAlchemyError):
        return False


async def _service_ok(client: httpx.AsyncClient, url: str) -> bool:
    try:
        response = await client.get(url)
    except httpx.HTTPError:
        return False
    return response.status_code == status.HTTP_200_OK


@app.get("/api/health/students", tags=["health"])
async def student_paths_health() -> JSONResponse:
    """One URL for an external uptime monitor covering what students rely on.

    Static /healthz only proves nginx is up; this fails when Relay is not
    ready, Relay cannot resolve public names, DNS filtering is down or the
    database is unreachable. Only fixed check names leave the server.
    """
    async with httpx.AsyncClient(timeout=3.0) as client:
        database, relay, relay_dns, dns = await asyncio.gather(
            _database_ok(),
            _service_ok(client, f"{settings.RELAY_MONITOR_URL}/readyz"),
            _service_ok(client, f"{settings.RELAY_MONITOR_URL}/upstreamz"),
            _service_ok(client, f"{settings.DNS_PLUGIN_URL}/health"),
        )
    checks = {
        "database": database,
        "relay": relay,
        "relay_dns": relay_dns,
        "dns": dns,
    }
    healthy = all(checks.values())
    return JSONResponse(
        status_code=status.HTTP_200_OK
        if healthy
        else status.HTTP_503_SERVICE_UNAVAILABLE,
        content={"status": "ok" if healthy else "degraded", "checks": checks},
        headers={"Cache-Control": "no-store"},
    )


@app.get("/api/health", response_model=DataResponse[dict], tags=["health"])
async def health() -> DataResponse[dict]:
    try:
        async with async_session_factory() as session:
            await session.execute(text("SELECT 1"))
        return DataResponse(data={"status": "ok", "database": "connected"})
    except (OSError, PostgresError, SQLAlchemyError) as exc:
        raise HTTPException(
            status_code=status.HTTP_503_SERVICE_UNAVAILABLE,
            detail="Database unavailable",
        ) from exc
