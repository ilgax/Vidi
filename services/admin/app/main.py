import logging
import os
import time
from collections.abc import AsyncIterator
from contextlib import asynccontextmanager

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
from app.core.limiter import limiter
from app.core.security import hash_password, verify_password
from app.database import async_session_factory, engine
from app.models.audit_event import AuditEvent
from app.models.user import User
from app.routers import (
    auth,
    dev,
    passkey,
    teacher_dns,
    teacher_lock_image,
    teacher_schedules,
    teacher_student_groups,
    teacher_students,
    teacher_tokens,
    ws,
)
from app.schemas import DataResponse

# ── Sentry ────────────────────────────────────────────────────────────────────

logger = logging.getLogger(__name__)

sentry_sdk.init(
    dsn=os.environ.get("SENTRY_DSN"),
    environment=os.environ.get("SENTRY_ENVIRONMENT", "development"),
    send_default_pii=False,
    traces_sample_rate=float(os.environ.get("SENTRY_TRACES_SAMPLE_RATE", "0.1")),
    enable_logs=True,
    integrations=[
        LoggingIntegration(
            sentry_logs_level=logging.INFO,
            level=logging.INFO,
            event_level=logging.ERROR,
        ),
    ],
)

if os.environ.get("SENTRY_DSN"):
    logger.info(
        "Sentry enabled: environment=%s",
        os.environ.get("SENTRY_ENVIRONMENT", "development"),
    )
else:
    logger.info("Sentry disabled: SENTRY_DSN not set")


access_logger = logging.getLogger("vidi.access")


# ── Middleware ────────────────────────────────────────────────────────────────


class RequestIDMiddleware:
    """Inject X-Request-ID into every response and attach it to log context."""

    def __init__(self, app: ASGIApp) -> None:
        self._app = app

    async def __call__(self, scope: Scope, receive: Receive, send: Send) -> None:
        if scope["type"] != "http":
            await self._app(scope, receive, send)
            return

        import uuid

        request_id = str(uuid.uuid4())
        scope["request_id"] = request_id

        async def send_with_id(message):
            if message["type"] == "http.response.start":
                headers = dict(message.get("headers", []))
                headers[b"x-request-id"] = request_id.encode()
                message["headers"] = list(headers.items())
            await send(message)

        await self._app(scope, receive, send_with_id)


class AccessLogMiddleware(BaseHTTPMiddleware):
    """Log requests and persist successful teacher-side mutations."""

    async def dispatch(self, request: Request, call_next):
        start = time.monotonic()
        response = await call_next(request)
        duration_ms = (time.monotonic() - start) * 1000

        # Sliding session: refresh token if it expires within 1 hour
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

        # Audit at the API boundary so every current and future successful
        # teacher mutation is covered even if a route forgets an explicit
        # audit() call. GET/HEAD/OPTIONS remain ordinary access logs, not
        # teacher activity events.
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

        access_logger.handle(record)
        return response


# ── Startup ────────────────────────────────────────────────────────────────────


async def _seed_dev_account() -> User:
    async with async_session_factory() as session:
        result = await session.execute(select(User).where(User.role == "dev"))
        existing: User | None = result.scalar_one_or_none()
        if existing is not None:
            if not verify_password(settings.DEV_PASSWORD, existing.password_hash):
                existing.password_hash = hash_password(settings.DEV_PASSWORD)
                existing.auth_version += 1
                await session.commit()
                logger.info("Dev account password synced (changed)")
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
    logger.info("Backend starting up")
    await _seed_dev_account()
    yield
    await engine.dispose()
    logger.info("Backend shutting down")


# ── App ───────────────────────────────────────────────────────────────────────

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

# Order matters: RequestIDMiddleware first so request_id is in scope
# before AccessLogMiddleware records it.
app.add_middleware(RequestIDMiddleware)
app.add_middleware(AccessLogMiddleware)

app.add_middleware(
    CORSMiddleware,
    allow_origins=[
        origin.strip() for origin in settings.CORS_ORIGINS.split(",") if origin.strip()
    ]
    or [settings.RP_ORIGIN],
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)

app.include_router(auth.router)
app.include_router(passkey.router)
app.include_router(dev.router)
app.include_router(ws.router)
app.include_router(teacher_students.router)
app.include_router(teacher_student_groups.router)
app.include_router(teacher_tokens.router)
app.include_router(teacher_dns.router)
app.include_router(teacher_schedules.router)
app.include_router(teacher_lock_image.router)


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
