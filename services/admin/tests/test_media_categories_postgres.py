"""Media category migration and job queries against a real Postgres."""

import importlib.util
import json
import os
import uuid
from datetime import UTC, datetime, timedelta
from pathlib import Path

import httpx
import pytest
from alembic.migration import MigrationContext
from alembic.operations import Operations
from sqlalchemy import text
from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine

from app.services import media_categories as mc

YOUTUBE = "com.google.android.youtube"


def _dsn() -> str:
    dsn = os.environ.get("VIDI_TEST_POSTGRES_URL")
    if not dsn:
        pytest.skip("VIDI_TEST_POSTGRES_URL is not set")
    return (
        dsn.replace("postgres://", "postgresql+asyncpg://")
        .replace("postgresql://", "postgresql+asyncpg://")
        .split("?")[0]
    )


def _migration():
    path = (
        Path(__file__).parents[1]
        / "alembic/versions/a1c2e3f4b5d6_media_activity_categories.py"
    )
    spec = importlib.util.spec_from_file_location("media_categories_migration", path)
    assert spec and spec.loader
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


async def test_migration_and_job_tag_wait_and_classify():
    schema = "media_categories_" + uuid.uuid4().hex
    engine = create_async_engine(
        _dsn(), connect_args={"server_settings": {"search_path": schema}}
    )
    migration = _migration()

    def migrate(connection, direction):
        with Operations.context(MigrationContext.configure(connection)):
            getattr(migration, direction)()

    now = datetime.now(UTC)
    settled = now - timedelta(minutes=5)
    device = uuid.uuid4()
    try:
        async with engine.begin() as connection:
            await connection.execute(text(f"CREATE SCHEMA {schema}"))
            await connection.execute(text("CREATE TABLE devices (id uuid PRIMARY KEY)"))
            await connection.execute(
                text(
                    """CREATE TABLE media_activities (
                    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
                    client_activity_id uuid NOT NULL DEFAULT gen_random_uuid(),
                    device_id uuid NOT NULL REFERENCES devices(id),
                    package_name text NOT NULL, app_name text NOT NULL,
                    title text, creator text, subtitle text,
                    artwork_sha256 text, app_icon_sha256 text,
                    media_duration_ms bigint,
                    first_started_at timestamptz NOT NULL,
                    last_ended_at timestamptz NOT NULL,
                    observed_playing_ms bigint NOT NULL,
                    created_at timestamptz NOT NULL DEFAULT now(),
                    updated_at timestamptz NOT NULL DEFAULT now())"""
                )
            )
            await connection.execute(
                text(
                    """CREATE TABLE media_activity_assets (
                    device_id uuid, sha256 text, mime_type text, width int,
                    height int, byte_size int, body bytea,
                    created_at timestamptz DEFAULT now(),
                    PRIMARY KEY (device_id, sha256))"""
                )
            )
            await connection.run_sync(migrate, "upgrade")
            await connection.run_sync(migrate, "downgrade")
            await connection.run_sync(migrate, "upgrade")
            await connection.execute(
                text("INSERT INTO devices VALUES (:device)"), {"device": device}
            )
            rows = [
                ("com.spotify.music", "Song", None, settled),
                ("com.google.android.apps.youtube.music", "Song 2", None, settled),
                ("com.android.chrome", "Page", None, settled),
                (YOUTUBE, "Ready", None, settled),
                (YOUTUBE, "Waiting for thumbnail", "e" * 64, settled),
                (YOUTUBE, "Just started", None, now),
                (YOUTUBE, None, None, settled),
            ]
            for package, title, artwork, created in rows:
                await connection.execute(
                    text(
                        """INSERT INTO media_activities (device_id, package_name,
                        app_name, title, artwork_sha256, first_started_at,
                        last_ended_at, observed_playing_ms, created_at)
                        VALUES (:device, :package, 'App', :title, :artwork,
                        :now, :now, 1, :created)"""
                    ),
                    {
                        "device": device,
                        "package": package,
                        "title": title,
                        "artwork": artwork,
                        "now": now,
                        "created": created,
                    },
                )

        def gemini(request):
            reply = {"category": "gaming", "confidence": 88}
            return httpx.Response(
                200,
                json={
                    "candidates": [
                        {
                            "content": {"parts": [{"text": json.dumps(reply)}]},
                            "finishReason": "STOP",
                        }
                    ]
                },
            )

        sessions = async_sessionmaker(engine, expire_on_commit=False)
        client = httpx.AsyncClient(transport=httpx.MockTransport(gemini))
        pacer = mc.Pacer(60_000)
        assert await mc.run_once(sessions, client, "key", "model", pacer, now) == 1
        assert await mc.run_once(sessions, client, "key", "model", pacer, now) == 0

        async with engine.connect() as connection:
            result = await connection.execute(
                text(
                    "SELECT package_name, title, category, category_confidence "
                    "FROM media_activities"
                )
            )
            categories = {(row[0], row[1]): (row[2], row[3]) for row in result}
            cached = await connection.scalar(
                text("SELECT count(*) FROM media_category_cache")
            )
        assert categories == {
            ("com.spotify.music", "Song"): ("music", None),
            ("com.google.android.apps.youtube.music", "Song 2"): ("music", None),
            ("com.android.chrome", "Page"): ("other", None),
            (YOUTUBE, "Ready"): ("gaming", 88),
            (YOUTUBE, "Waiting for thumbnail"): (None, None),
            (YOUTUBE, "Just started"): (None, None),
            (YOUTUBE, None): (None, None),
        }
        assert cached == 1
    finally:
        async with engine.begin() as connection:
            await connection.execute(text(f"DROP SCHEMA IF EXISTS {schema} CASCADE"))
        await engine.dispose()
