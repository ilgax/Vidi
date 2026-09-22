"""Run device-operation handlers against the real Admin and Core migration chain."""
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
    name = "device_operations_" + uuid.uuid4().hex
    admin = await asyncpg.connect(dsn)
    try:
        await admin.execute(f'CREATE DATABASE "{name}"')
        migrated = with_database(dsn, name)
        env = {**os.environ, "DATABASE_URL": migrated.replace("postgres://", "postgresql+asyncpg://")}
        result = await asyncio.to_thread(subprocess.run, [sys.executable, "-m", "alembic", "upgrade", "head"], cwd=Path(__file__).resolve().parents[1], env=env, capture_output=True, text=True, timeout=900)
        assert result.returncode == 0, result.stdout + result.stderr
        env = {**os.environ, "VIDI_DEVICE_OPERATIONS_PROBE": migrated}
        result = await asyncio.to_thread(subprocess.run, [probe, "-test.run=^TestDeviceOperationsMigratedSchemaProbe$", "-test.v"], cwd=Path(__file__).resolve().parents[2] / "core" / "internal" / "api", env=env, capture_output=True, text=True, timeout=180)
        print(result.stdout)
        assert result.returncode == 0, result.stdout + result.stderr
        assert "PASS" in result.stdout
    finally:
        await admin.execute(f'DROP DATABASE IF EXISTS "{name}" WITH (FORCE)')
        await admin.close()


def test_device_operations_production_migration_chain() -> None:
    dsn, probe = os.getenv("VIDI_TEST_POSTGRES_URL"), os.getenv("VIDI_TRANSFER_CORE_PROBE")
    if not dsn or not probe:
        pytest.skip("isolated PostgreSQL and compiled Core integration probe required")
    asyncio.run(run_probe(dsn, probe))
