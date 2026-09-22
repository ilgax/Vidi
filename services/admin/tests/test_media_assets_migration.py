"""Exercise the actual Alembic upgrade/downgrade in an isolated PostgreSQL schema."""

import importlib.util
import os
import uuid
from pathlib import Path

import pytest
from alembic.migration import MigrationContext
from alembic.operations import Operations
from sqlalchemy import text
from sqlalchemy.ext.asyncio import create_async_engine


async def test_media_assets_migration_preserves_old_rows_and_constraints():
    dsn = os.environ.get("VIDI_TEST_POSTGRES_URL")
    if not dsn:
        pytest.skip("VIDI_TEST_POSTGRES_URL is not set")
    dsn = (
        dsn.replace("postgres://", "postgresql+asyncpg://")
        .replace("postgresql://", "postgresql+asyncpg://")
        .split("?")[0]
    )
    engine = create_async_engine(dsn)
    schema = "media_assets_migration_" + uuid.uuid4().hex
    path = (
        Path(__file__).parents[1]
        / "alembic/versions/d5e6f7a8b9c0_media_activity_assets.py"
    )
    spec = importlib.util.spec_from_file_location("media_assets_migration", path)
    assert spec and spec.loader
    migration = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(migration)

    def migrate(connection, direction):
        with Operations.context(MigrationContext.configure(connection)):
            getattr(migration, direction)()

    try:
        async with engine.begin() as connection:
            await connection.execute(text(f"CREATE SCHEMA {schema}"))
            await connection.execute(text(f"SET LOCAL search_path TO {schema}"))
            await connection.execute(text("CREATE TABLE devices (id uuid PRIMARY KEY)"))
            await connection.execute(
                text(
                    "CREATE TABLE media_activities (id uuid PRIMARY KEY, device_id uuid REFERENCES devices(id))"
                )
            )
            await connection.execute(
                text(
                    "INSERT INTO devices VALUES ('00000000-0000-0000-0000-000000000001')"
                )
            )
            await connection.execute(
                text(
                    "INSERT INTO media_activities VALUES ('00000000-0000-0000-0000-000000000002', '00000000-0000-0000-0000-000000000001')"
                )
            )
            await connection.run_sync(migrate, "upgrade")
            row = (
                await connection.execute(
                    text("SELECT artwork_sha256, app_icon_sha256 FROM media_activities")
                )
            ).one()
            assert tuple(row) == (None, None)
            assert (
                await connection.execute(
                    text("SELECT count(*) FROM media_activity_assets")
                )
            ).scalar() == 0
            for invalid in ["A" * 64, "abc", "", "a" * 65]:
                with pytest.raises(
                    Exception, match="ck_media_activities_artwork_sha256"
                ):
                    async with connection.begin_nested():
                        await connection.execute(
                            text("UPDATE media_activities SET artwork_sha256=:hash"),
                            {"hash": invalid},
                        )
            await connection.execute(
                text("UPDATE media_activities SET artwork_sha256=:hash"),
                {"hash": "a" * 64},
            )
            await connection.run_sync(migrate, "downgrade")
            assert (
                await connection.execute(text("SELECT count(*) FROM media_activities"))
            ).scalar() == 1
            await connection.run_sync(migrate, "upgrade")
    finally:
        async with engine.begin() as connection:
            await connection.execute(text(f"DROP SCHEMA IF EXISTS {schema} CASCADE"))
        await engine.dispose()
