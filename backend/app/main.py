import logging.config
from contextlib import asynccontextmanager
from typing import AsyncIterator

from fastapi import FastAPI
from fastapi.middleware.cors import CORSMiddleware
from slowapi import _rate_limit_exceeded_handler as rate_limit_handler
from slowapi.errors import RateLimitExceeded
from sqlalchemy import select

from app.config import settings
from app.core.limiter import limiter
from app.core.security import hash_password
from app.database import async_session_factory, engine
from app.models.user import User
from app.schemas import DataResponse
from app.services.monitor_service import start_monitor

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
        existing: User | None = result.scalar_one_or_none()
        if existing is not None:
            return existing

        dev_user = User(
            name="dev",
            password_hash=hash_password(settings.DEV_PASSWORD),
            role="dev",
        )
        session.add(dev_user)
        await session.flush()  # assigns dev_user.id before we reference it
        dev_user.created_by = dev_user.id
        await session.commit()
        logger.info("Dev account created")
        return dev_user


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    logger.info("Vidi backend starting up")
    await _seed_dev_account()

    # Start background monitor service
    start_monitor()

    yield
    await engine.dispose()
    logger.info("Vidi backend shutting down")


app = FastAPI(
    title="Vidi",
    description="Student device monitoring platform - 見張る",
    version="0.1.0",
    docs_url="/api/docs",
    redoc_url="/api/redoc",
    openapi_url="/api/openapi.json",
    lifespan=lifespan,
)

app.state.limiter = limiter
app.add_exception_handler(RateLimitExceeded, rate_limit_handler)

app.add_middleware(
    CORSMiddleware,
    allow_origins=[
        "https://panel.sayackac.net",
        "http://localhost:5173",
        "http://127.0.0.1:5173",
    ],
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
