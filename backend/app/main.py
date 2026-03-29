import logging.config
import uuid
from contextlib import asynccontextmanager
from datetime import datetime, timedelta, timezone
from typing import AsyncIterator

from fastapi import FastAPI
from fastapi.middleware.cors import CORSMiddleware
from slowapi import _rate_limit_exceeded_handler
from slowapi.errors import RateLimitExceeded
from sqlalchemy import select, update

from app.config import settings
from app.core.limiter import limiter
from app.core.security import hash_password
from app.database import async_session_factory, engine
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.user import User
from app.schemas import DataResponse

# Fixed UUIDs for test fixtures — stable across restarts so test.py can reference them
_TEST_STUDENT_ID = uuid.UUID("00000000-0000-0000-0000-000000000001")
_TEST_DEVICE_ID = uuid.UUID("00000000-0000-0000-0000-000000000002")
_TEST_ENROLLMENT_TOKEN = "test-enroll-1"

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s %(levelname)s %(name)s — %(message)s",
)
logger = logging.getLogger(__name__)


async def _seed_dev_account() -> User:
    async with async_session_factory() as session:
        result = await session.execute(
            select(User).where(User.role == "dev")
        )
        existing = result.scalar_one_or_none()
        if existing is not None:
            return existing

        dev = User(
            name="dev",
            password_hash=hash_password(settings.DEV_PASSWORD),
            role="dev",
        )
        session.add(dev)
        await session.flush()  # assigns dev.id before we reference it
        dev.created_by = dev.id
        await session.commit()
        logger.info("Dev account created")
        return dev


async def _seed_test_fixtures(dev_id: uuid.UUID) -> None:
    """Seed fixed-ID fixtures used by test.py. Idempotent — skips rows that already exist."""
    async with async_session_factory() as session:
        result = await session.execute(
            select(User).where(User.id == _TEST_STUDENT_ID)
        )
        if result.scalar_one_or_none() is None:
            session.add(User(
                id=_TEST_STUDENT_ID,
                name="Test",
                surname="Student",
                password_hash=hash_password("testpassword"),
                role="student",
                created_by=dev_id,
            ))
            await session.flush()  # must exist before device FK resolves

        result = await session.execute(
            select(Device).where(Device.id == _TEST_DEVICE_ID)
        )
        if result.scalar_one_or_none() is None:
            session.add(Device(
                id=_TEST_DEVICE_ID,
                student_id=_TEST_STUDENT_ID,
                udid="TEST-DEVICE-UDID-001",
                platform="ios",
                name="Test iPad",
            ))

        result = await session.execute(
            select(EnrollmentToken).where(EnrollmentToken.token == _TEST_ENROLLMENT_TOKEN)
        )
        if result.scalar_one_or_none() is None:
            session.add(EnrollmentToken(
                token=_TEST_ENROLLMENT_TOKEN,
                student_id=_TEST_STUDENT_ID,
                created_by=dev_id,
                # Far-future expiry; test.py resets this to +15 min before each run
                expires_at=datetime.now(timezone.utc) + timedelta(days=3650),
            ))

        # Backfill created_by for the test student in case the row was seeded
        # before this column was populated (idempotent check skips re-insertion).
        await session.execute(
            update(User)
            .where(User.id == _TEST_STUDENT_ID, User.created_by == None)  # noqa: E711
            .values(created_by=dev_id)
        )

        await session.commit()
        logger.info("Test fixtures seeded")


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    logger.info("MiHRu backend starting up")
    dev = await _seed_dev_account()
    await _seed_test_fixtures(dev.id)
    yield
    await engine.dispose()
    logger.info("MiHRu backend shutting down")


app = FastAPI(
    title="MiHRu",
    description="Student device monitoring platform - 見張る",
    version="0.1.0",
    docs_url="/api/docs",
    redoc_url="/api/redoc",
    openapi_url="/api/openapi.json",
    lifespan=lifespan,
)

app.state.limiter = limiter
app.add_exception_handler(RateLimitExceeded, _rate_limit_exceeded_handler)

app.add_middleware(
    CORSMiddleware,
    allow_origins=["*"],  # TODO: restrict to dashboard origin in production
    allow_credentials=True,
    allow_methods=["*"],
    allow_headers=["*"],
)

from app.routers import auth, dev, dns, mdm, passkey, teacher, ws

app.include_router(auth.router)
app.include_router(passkey.router)
app.include_router(dev.router)
app.include_router(dns.router)
app.include_router(mdm.router)
app.include_router(teacher.router)
app.include_router(ws.router)


@app.get("/api/health", response_model=DataResponse[dict], tags=["health"])
async def health() -> DataResponse[dict]:
    return DataResponse(data={"status": "ok"})
