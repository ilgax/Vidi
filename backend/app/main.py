import logging.config
from contextlib import asynccontextmanager
from typing import AsyncIterator

from fastapi import FastAPI
from fastapi.middleware.cors import CORSMiddleware
from slowapi import _rate_limit_exceeded_handler
from slowapi.errors import RateLimitExceeded
from sqlalchemy import select

from app.config import settings
from app.core.limiter import limiter
from app.core.security import hash_password
from app.database import async_session_factory, engine
from app.models.user import User
from app.schemas import DataResponse

logging.basicConfig(
    level=logging.INFO,
    format="%(asctime)s %(levelname)s %(name)s — %(message)s",
)
logger = logging.getLogger(__name__)


async def _seed_dev_account() -> None:
    async with async_session_factory() as session:
        result = await session.execute(
            select(User).where(User.email == settings.DEV_EMAIL)
        )
        if result.scalar_one_or_none() is not None:
            return

        dev = User(
            email=settings.DEV_EMAIL,
            password_hash=hash_password(settings.DEV_PASSWORD),
            role="dev",
        )
        session.add(dev)
        await session.flush()  # assigns dev.id before we reference it
        dev.created_by = dev.id
        await session.commit()
        logger.info("Dev account created: %s", settings.DEV_EMAIL)


@asynccontextmanager
async def lifespan(app: FastAPI) -> AsyncIterator[None]:
    logger.info("MiHRu backend starting up")
    await _seed_dev_account()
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

from app.routers import auth, dns, mdm, teacher

app.include_router(auth.router)
app.include_router(dns.router)
app.include_router(mdm.router)
app.include_router(teacher.router)


@app.get("/api/health", response_model=DataResponse[dict], tags=["health"])
async def health() -> DataResponse[dict]:
    return DataResponse(data={"status": "ok"})
