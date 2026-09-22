"""Exercise the actual Alembic upgrade/downgrade in an isolated PostgreSQL schema."""

import asyncio
import importlib.util
import os
import re
import subprocess
import sys
import uuid
from pathlib import Path
from urllib.parse import urlsplit, urlunsplit

import asyncpg
import pytest
from alembic.config import Config
from alembic.migration import MigrationContext
from alembic.operations import Operations
from alembic.script import ScriptDirectory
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
        / "alembic/versions/7f2a9c1e6b84_media_activity_assets.py"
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


ADMIN_ROOT = Path(__file__).resolve().parents[1]
MEDIA_ASSET_REVISION = "7f2a9c1e6b84"
MEDIA_ASSET_PARENT = "c4d5e6f7a8b9"


def media_asset_migration_scripts():
    config = Config(str(ADMIN_ROOT / "alembic.ini"))
    config.set_main_option("script_location", str(ADMIN_ROOT / "alembic"))
    return ScriptDirectory.from_config(config)


def test_media_assets_revision_is_unique_in_single_head_history():
    scripts = media_asset_migration_scripts()
    revisions = []
    for path in (ADMIN_ROOT / "alembic/versions").glob("*.py"):
        match = re.search(
            r"^revision(?:\s*:\s*str)?\s*=\s*[\"']([^\"']+)[\"']",
            path.read_text(),
            re.MULTILINE,
        )
        if match:
            revisions.append(match.group(1))
    assert len(revisions) == len(set(revisions)), "duplicate Alembic revision IDs"
    assert len(scripts.get_heads()) == 1
    assert (
        scripts.get_revision(MEDIA_ASSET_REVISION).down_revision == MEDIA_ASSET_PARENT
    )
    history = [revision.revision for revision in scripts.walk_revisions()]
    index = history.index(MEDIA_ASSET_REVISION)
    assert history[index + 1] == MEDIA_ASSET_PARENT


@pytest.mark.parametrize(
    "existing_revision", [None, MEDIA_ASSET_PARENT], ids=["fresh", "existing-parent"]
)
async def test_media_assets_full_chain_upgrade_and_downgrade(existing_revision):
    """Use the real CLI and a disposable TimescaleDB database, as in CI."""
    dsn = os.environ.get("VIDI_TEST_POSTGRES_URL")
    if not dsn:
        pytest.skip("VIDI_TEST_POSTGRES_URL is not set")
    head = media_asset_migration_scripts().get_current_head()
    database = "media_assets_chain_" + uuid.uuid4().hex
    parts = urlsplit(dsn)
    migrated_dsn = urlunsplit(
        (parts.scheme, parts.netloc, f"/{database}", parts.query, parts.fragment)
    )
    environment = {
        **os.environ,
        "DATABASE_URL": migrated_dsn.replace(
            "postgres://", "postgresql+asyncpg://"
        ).replace("postgresql://", "postgresql+asyncpg://"),
    }

    async def alembic(*arguments):
        result = await asyncio.to_thread(
            subprocess.run,
            [sys.executable, "-m", "alembic", *arguments],
            cwd=ADMIN_ROOT,
            env=environment,
            capture_output=True,
            text=True,
            timeout=900,
            check=False,
        )
        assert result.returncode == 0, result.stdout + result.stderr
        return result.stdout

    admin = await asyncpg.connect(dsn)
    connection = None
    try:
        await admin.execute(f'CREATE DATABASE "{database}"')
        if existing_revision:
            await alembic("upgrade", existing_revision)
        connection = await asyncpg.connect(migrated_dsn)
        if existing_revision:
            assert (
                await connection.fetchval("SELECT version_num FROM alembic_version")
                == MEDIA_ASSET_PARENT
            )
            student, device = uuid.uuid4(), uuid.uuid4()
            await connection.execute(
                "INSERT INTO users(id,password_hash,role,is_active) VALUES($1,'fixture','student',true)",
                student,
            )
            await connection.execute(
                "INSERT INTO devices(id,student_id,udid,platform) VALUES($1,$2,$3,'android')",
                device,
                student,
                str(device),
            )
            await connection.execute(
                """INSERT INTO media_activities(client_activity_id,device_id,package_name,app_name,
                    first_started_at,last_ended_at,observed_playing_ms)
                    VALUES($1,$2,'example.media','Media',now()-interval '1 minute',now(),60000)""",
                uuid.uuid4(),
                device,
            )
        await alembic("upgrade", "head")
        assert (
            await connection.fetchval("SELECT version_num FROM alembic_version") == head
        )
        assert (
            await connection.fetchval("SELECT count(*) FROM media_activity_assets") == 0
        )
        if existing_revision:
            assert tuple(
                await connection.fetchrow(
                    "SELECT artwork_sha256,app_icon_sha256,observed_playing_ms FROM media_activities"
                )
            ) == (None, None, 60000)
        await alembic("downgrade", MEDIA_ASSET_PARENT)
        assert (
            await connection.fetchval("SELECT version_num FROM alembic_version")
            == MEDIA_ASSET_PARENT
        )
        assert (
            await connection.fetchval("SELECT to_regclass('media_activity_assets')")
            is None
        )
        assert (
            await connection.fetchval("""SELECT count(*) FROM information_schema.columns
            WHERE table_schema='public' AND table_name='media_activities'
              AND column_name IN ('artwork_sha256','app_icon_sha256')""")
            == 0
        )
        if existing_revision:
            assert (
                await connection.fetchval(
                    "SELECT observed_playing_ms FROM media_activities"
                )
                == 60000
            )
        await alembic("upgrade", "head")
        assert (
            await connection.fetchval("SELECT version_num FROM alembic_version") == head
        )
    finally:
        if connection is not None:
            await connection.close()
        await admin.execute(f'DROP DATABASE IF EXISTS "{database}" WITH (FORCE)')
        await admin.close()
