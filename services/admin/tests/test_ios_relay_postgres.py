"""Real migration replay and Blackbox privacy, without enrolling an iPad."""

import importlib.util
import os
from pathlib import Path

import asyncpg
import pytest
from alembic.migration import MigrationContext
from alembic.operations import Operations
from sqlalchemy.ext.asyncio import create_async_engine

from tests.test_blackbox_postgres import blackbox_db as blackbox_db  # noqa: PLC0414


async def test_relay_migration_replay_and_blackbox_redaction(blackbox_db):
    connection, client, device, _ = blackbox_db
    await connection.execute(
        "CREATE TABLE system_settings(key text PRIMARY KEY,value jsonb,"
        "updated_at timestamptz NOT NULL DEFAULT now())"
    )
    before = await connection.fetchval(
        "SELECT ios_dns_config FROM devices WHERE id=$1", device
    )
    schema = await connection.fetchval("SELECT current_schema()")
    spec = importlib.util.spec_from_file_location(
        "relay_migration", Path("alembic/versions/f8b9c0d1e2f3_ios_relay.py")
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
        identity_spec = importlib.util.spec_from_file_location(
            "relay_identity_migration",
            Path("alembic/versions/f9c0d1e2f3a4_relay_identity.py"),
        )
        identity_migration = importlib.util.module_from_spec(identity_spec)
        identity_spec.loader.exec_module(identity_migration)
        await connection.execute(
            "ALTER TABLE mdm_commands ADD purpose text DEFAULT '', ADD plist text DEFAULT '', ADD error_message text, ADD profile_identifier text DEFAULT ''"
        )
        for step in ("upgrade", "upgrade", "downgrade", "upgrade"):
            async with engine.begin() as conn:

                def apply_identity(sync, step=step):
                    identity_migration.op = Operations(MigrationContext.configure(sync))
                    getattr(identity_migration, step)()

                await conn.run_sync(apply_identity)

        endpoint_spec = importlib.util.spec_from_file_location(
            "relay_endpoint_migration",
            Path("alembic/versions/a2b3c4d5e6f7_ios_relay_canonical_endpoint.py"),
        )
        endpoint_migration = importlib.util.module_from_spec(endpoint_spec)
        endpoint_spec.loader.exec_module(endpoint_migration)

        async def apply_endpoint(step):
            async with engine.begin() as conn:

                def apply(sync, step=step):
                    endpoint_migration.op = Operations(MigrationContext.configure(sync))
                    getattr(endpoint_migration, step)()

                await conn.run_sync(apply)

        async def endpoint_value():
            return await connection.fetchval(
                "SELECT value->>'endpoint' FROM system_settings WHERE key='ios_relay'"
            )

        assert await endpoint_value() == endpoint_migration.CANONICAL_ENDPOINT
        # A custom endpoint is never overwritten.
        await connection.execute(
            "UPDATE system_settings SET value = jsonb_set(value::jsonb,'{endpoint}',to_jsonb('https://custom.example/'::text))::jsonb WHERE key='ios_relay'"
        )
        await apply_endpoint("upgrade")
        assert await endpoint_value() == "https://custom.example/"
        # Exactly the retired default moves, idempotently, and reverts narrowly.
        await connection.execute(
            "UPDATE system_settings SET value = jsonb_set(value::jsonb,'{endpoint}',to_jsonb($1::text))::jsonb WHERE key='ios_relay'",
            endpoint_migration.RETIRED_ENDPOINT,
        )
        await apply_endpoint("upgrade")
        assert await endpoint_value() == endpoint_migration.CANONICAL_ENDPOINT
        await apply_endpoint("upgrade")
        assert await endpoint_value() == endpoint_migration.CANONICAL_ENDPOINT
        await apply_endpoint("downgrade")
        assert await endpoint_value() == endpoint_migration.RETIRED_ENDPOINT
        await apply_endpoint("upgrade")
        assert await endpoint_value() == endpoint_migration.CANONICAL_ENDPOINT

        assert (
            await connection.fetchval(
                "SELECT ios_dns_config FROM devices WHERE id=$1", device
            )
            == before
        )
        assert (
            await connection.fetchval(
                "SELECT value->>'fleet_enabled' FROM system_settings WHERE key='ios_relay'"
            )
            == "false"
        )
        with pytest.raises(asyncpg.CheckViolationError):
            await connection.execute(
                "INSERT INTO ios_relay_devices(device_id,runtime_override) VALUES($1,'teacher-bypass')",
                device,
            )
        for metadata in (
            '{"authorization":"secret"}',
            '{"challenge":"secret"}',
            '{"status":"Bearer secret"}',
            '{"private_key":"secret"}',
        ):
            with pytest.raises(asyncpg.CheckViolationError):
                await connection.execute(
                    "INSERT INTO device_blackbox_events(device_id,service,category,event_type,metadata) VALUES($1,'relay','network','relay.failed',$2::jsonb)",
                    device,
                    metadata,
                )
        await connection.execute(
            "INSERT INTO device_blackbox_events(device_id,service,category,event_type,metadata) VALUES($1,'relay','network','relay.authenticated','{\"status\":\"healthy\"}')",
            device,
        )
        response = await client.get(f"/api/dev/blackbox/devices/{device}/timeline")
        assert response.status_code == 200
        assert "relay.authenticated" in response.text
    finally:
        await engine.dispose()


def test_relay_endpoint_migration_rewrites_only_the_retired_default():
    migration = Path(
        "alembic/versions/a2b3c4d5e6f7_ios_relay_canonical_endpoint.py"
    ).read_text(encoding="utf-8")

    assert 'revision = "a2b3c4d5e6f7"' in migration
    assert 'down_revision = "f9c0d1e2f3a4"' in migration
    assert "https://relay.umitylmz.com/.well-known/masque/udp/" in migration
    assert "https://relay.vidi.ilgax.dev/.well-known/masque/udp/" in migration
    assert "value->>'endpoint' = :old_endpoint" in migration
    assert "key = 'ios_relay'" in migration
    assert "DROP TABLE" not in migration
    assert "DELETE" not in migration
