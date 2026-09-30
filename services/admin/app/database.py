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
    """Yield a request session pinned to one connection.

    Pinning lets session-level advisory locks (the teacher ownership gate)
    outlive the handler's own commits, as Core's request gate does.
    """
    from app.core.ownership import release_teacher_ownership

    async with engine.connect() as connection:
        session = AsyncSession(bind=connection, expire_on_commit=False)
        try:
            yield session
        finally:
            await session.close()
            await release_teacher_ownership(session, connection)
