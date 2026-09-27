"""Master-to-feature migration, rollback, and real Core authorization probe."""

import asyncio
import os
import subprocess
import sys
import uuid
from pathlib import Path

import asyncpg
import pytest

from tests.test_overview_screen_time_migrated import with_database


async def run_probe(dsn: str, probe: str) -> None:
    name = "developer_controls_" + uuid.uuid4().hex
    admin = await asyncpg.connect(dsn)
    root = Path(__file__).resolve().parents[1]
    try:
        await admin.execute(f'CREATE DATABASE "{name}"')
        migrated = with_database(dsn, name)
        env = {
            **os.environ,
            "DATABASE_URL": migrated.replace(
                "postgres://", "postgresql+asyncpg://"
            ).replace("postgresql://", "postgresql+asyncpg://"),
        }
        for arguments in (
            ("upgrade", "e6f7a8b9c0d1"),
            ("upgrade", "head"),
            ("downgrade", "e6f7a8b9c0d1"),
            ("upgrade", "head"),
        ):
            result = await asyncio.to_thread(
                subprocess.run,
                [sys.executable, "-m", "alembic", *arguments],
                cwd=root,
                env=env,
                capture_output=True,
                text=True,
                timeout=900,
            )
            assert result.returncode == 0, result.stdout + result.stderr
        result = await asyncio.to_thread(
            subprocess.run,
            [probe, "-test.run=^TestDeveloperControlsMigratedSchemaProbe$", "-test.v"],
            cwd=root.parent / "core" / "internal" / "api",
            env={**os.environ, "VIDI_DEV_CONTROLS_PROBE": migrated},
            capture_output=True,
            text=True,
            timeout=180,
        )
        print(result.stdout)
        assert result.returncode == 0, result.stdout + result.stderr
        assert "PASS" in result.stdout
    finally:
        await admin.execute(f'DROP DATABASE IF EXISTS "{name}" WITH (FORCE)')
        await admin.close()


def test_developer_controls_production_migration_chain() -> None:
    dsn, probe = (
        os.getenv("VIDI_TEST_POSTGRES_URL"),
        os.getenv("VIDI_TRANSFER_CORE_PROBE"),
    )
    if not dsn or not probe:
        pytest.skip("isolated PostgreSQL and compiled Core integration probe required")
    asyncio.run(run_probe(dsn, probe))
