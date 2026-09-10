from collections.abc import AsyncGenerator

from sqlalchemy.ext.asyncio import AsyncSession, async_sessionmaker, create_async_engine
from sqlalchemy.orm import DeclarativeBase

from app.config import settings


class Base(DeclarativeBase):
    pass


engine = create_async_engine(
    settings.DATABASE_URL,
    echo=False,
    pool_pre_ping=True,
    pool_size=settings.ADMIN_DB_POOL_SIZE,
    max_overflow=settings.ADMIN_DB_MAX_OVERFLOW,
    pool_use_lifo=True,
    pool_recycle=3600,
    pool_timeout=10,
    connect_args={
        "command_timeout": 30,
        "timeout": 10,
        "server_settings": {
            "application_name": "vidi-admin",
            "statement_timeout": "30000",
        },
    },
)

async_session_factory: async_sessionmaker[AsyncSession] = async_sessionmaker(
    engine,
    class_=AsyncSession,
    expire_on_commit=False,
)


async def get_session() -> AsyncGenerator[AsyncSession, None]:
    async with async_session_factory() as session:
        yield session
