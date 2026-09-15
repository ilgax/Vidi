"""Replay v2 migration on legacy state and enforce credential storage boundaries."""

import importlib.util
import os
from pathlib import Path

import asyncpg
import pytest
from alembic.migration import MigrationContext
from alembic.operations import Operations
from sqlalchemy.ext.asyncio import create_async_engine

from tests.test_blackbox_postgres import blackbox_db as blackbox_db  # noqa: PLC0414


async def test_dns_v2_migration_preserves_legacy_and_guards_secrets(blackbox_db):
    connection, client, device, _ = blackbox_db
    schema = await connection.fetchval("SELECT current_schema()")
    # Current ORM metadata includes additive columns; reconstruct the prior schema.
    for table, columns in {
        "devices": (
            "dns_credential_hash",
            "dns_credential_created_at",
            "dns_credential_last_used_at",
        ),
        "enrollment_tokens": (
            "dns_credential_hash",
            "dns_credential_created_at",
            "dns_credential_nonce",
        ),
    }.items():
        for column in columns:
            await connection.execute(f"ALTER TABLE {table} DROP COLUMN {column}")
    before = await connection.fetchval(
        "SELECT ios_dns_config FROM devices WHERE id=$1", device
    )
    spec = importlib.util.spec_from_file_location(
        "dns_v2_migration", Path("alembic/versions/f7a8b9c0d1e2_dns_v2.py")
    )
    migration = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(migration)
    url = (
        os.environ["VIDI_TEST_POSTGRES_URL"]
        .replace("postgres://", "postgresql://")
        .replace("postgresql://", "postgresql+asyncpg://")
    )
    engine = create_async_engine(
        url, connect_args={"server_settings": {"search_path": schema}}
    )
    try:
        for step in ("upgrade", "downgrade", "upgrade"):
            async with engine.begin() as conn:

                def apply(sync, step=step):
                    migration.op = Operations(MigrationContext.configure(sync))
                    getattr(migration, step)()

                await conn.run_sync(apply)
        assert (
            await connection.fetchval(
                "SELECT ios_dns_config FROM devices WHERE id=$1", device
            )
            == before
        )
        assert (
            await connection.fetchval(
                "SELECT dns_credential_hash FROM devices WHERE id=$1", device
            )
            is None
        )
        with pytest.raises(asyncpg.CheckViolationError):
            await connection.execute(
                "UPDATE devices SET dns_credential_hash=$2 WHERE id=$1",
                device,
                b"short",
            )
        with pytest.raises(asyncpg.CheckViolationError):
            await connection.execute(
                "INSERT INTO device_blackbox_events(device_id,service,category,event_type,metadata) VALUES($1,'dns','dns','dns.failed',$2::jsonb)",
                device,
                '{"path":"/dns-query/id/never-persist-this"}',
            )
        await connection.execute(
            "UPDATE devices SET dns_credential_hash=$2,dns_credential_created_at=now() WHERE id=$1",
            device,
            b"x" * 32,
        )
        summary = await client.get(f"/api/dev/blackbox/devices/{device}")
        assert summary.status_code == 200
        assert "dns_credential_hash" not in summary.text
        assert "dns_credential_created_at" in summary.text
    finally:
        await engine.dispose()
