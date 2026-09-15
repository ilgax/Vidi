"""Real storage contract: migration, append capture, search and keyset timeline."""

import importlib.util
import os
import uuid
from datetime import UTC, datetime, timedelta
from pathlib import Path

import asyncpg
import httpx
import pytest
from fastapi import FastAPI
from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine

from app.core.permissions import get_current_user
from app.database import Base, get_session
from app.models.audit_event import AuditEvent
from app.models.block_rule import BlockRule
from app.models.device import Device
from app.models.dns_log import DnsLog
from app.models.enrollment_token import EnrollmentToken
from app.models.schedule import Schedule
from app.models.user import User
from app.routers.dev_blackbox import router
from tests.conftest import make_user


@pytest.fixture
async def blackbox_db():
    url = os.getenv("VIDI_TEST_POSTGRES_URL")
    if not url:
        pytest.skip("VIDI_TEST_POSTGRES_URL is required")
    schema = "blackbox_" + uuid.uuid4().hex
    connection = await asyncpg.connect(url)
    await connection.execute(f"CREATE SCHEMA {schema}; SET search_path TO {schema}")
    engine = create_async_engine(
        url.replace("postgres://", "postgresql://").replace(
            "postgresql://", "postgresql+asyncpg://"
        ),
        connect_args={"server_settings": {"search_path": schema}},
    )
    try:
        async with engine.begin() as conn:
            await conn.run_sync(
                lambda sync: Base.metadata.create_all(
                    sync,
                    tables=[
                        User.__table__,
                        Device.__table__,
                        EnrollmentToken.__table__,
                        DnsLog.__table__,
                        AuditEvent.__table__,
                        Schedule.__table__,
                        BlockRule.__table__,
                    ],
                )
            )

        def apply_migration(sync):
            from alembic.migration import MigrationContext
            from alembic.operations import Operations

            spec = importlib.util.spec_from_file_location(
                "blackbox_migration",
                Path("alembic/versions/f6b7c8d9e0a1_device_blackbox.py"),
            )
            migration = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(migration)
            migration.op = Operations(MigrationContext.configure(sync))
            migration.upgrade()
            migration.downgrade()
            migration.upgrade()

        async with engine.begin() as conn:
            await conn.run_sync(apply_migration)
        await connection.execute("""
          CREATE TABLE incidents(id uuid PRIMARY KEY,device_id uuid,type text,state text,teacher_severity text,dev_severity text,requires_attention bool,first_seen_at timestamptz,last_seen_at timestamptz,resolved_at timestamptz);
          CREATE TABLE incident_events(id bigserial PRIMARY KEY,incident_id uuid REFERENCES incidents(id) ON DELETE CASCADE,occurred_at timestamptz,kind text,details jsonb);
          CREATE TABLE mdm_commands(id uuid PRIMARY KEY,device_id uuid,command_uuid uuid,request_type text,state text,created_at timestamptz,completed_at timestamptz,acknowledged_at timestamptz);
          CREATE TABLE mdm_profiles(device_id uuid,identifier text,display_name text,installed bool,installed_at timestamptz,removed_at timestamptz);
          CREATE TABLE vpn_recovery_requests(id uuid,device_id uuid,requested_at timestamptz,received_at timestamptz,completed_at timestamptz,status text);
          CREATE TABLE app_access_requests(id uuid,device_id uuid,created_at timestamptz,resolved_at timestamptz,package_name text,status text);
        """)
        await connection.execute(
            Path("../core/internal/db/blackbox.sql").read_text(encoding="utf-8")
        )
        student, device = uuid.uuid4(), uuid.uuid4()
        await connection.execute(
            "INSERT INTO users(id,name,role,password_hash) VALUES($1,'Hasan','student','unused')",
            student,
        )
        await connection.execute(
            "INSERT INTO devices(id,student_id,udid,platform,name,model) VALUES($1,$2,'test-udid','ios','School iPad','iPad15,7')",
            device,
            student,
        )
        app = FastAPI()
        app.include_router(router)
        factory = async_sessionmaker(engine, expire_on_commit=False)

        async def session():
            async with factory() as value:
                yield value

        app.dependency_overrides[get_session] = session
        app.dependency_overrides[get_current_user] = lambda: make_user(
            uuid.uuid4(), "dev"
        )
        async with httpx.AsyncClient(
            transport=httpx.ASGITransport(app=app), base_url="http://test"
        ) as client:
            yield connection, client, device, student
    finally:
        await engine.dispose()
        await connection.execute(f"DROP SCHEMA {schema} CASCADE")
        await connection.close()


async def test_search_current_state_and_no_high_volume_duplication(blackbox_db):
    conn, client, device, _student = blackbox_db
    for query in ["Hasan", "School iPad", str(device), "test-udid"]:
        response = await client.get("/api/dev/blackbox/devices", params={"q": query})
        assert response.status_code == 200, response.text
        assert response.json()["data"]["items"][0]["id"] == str(device)
    assert not (
        await client.get("/api/dev/blackbox/devices", params={"q": "%"})
    ).json()["data"]["items"]
    count = await conn.fetchval("SELECT count(*) FROM device_blackbox_events")
    await conn.executemany(
        "INSERT INTO dns_logs(device_id,domain) VALUES($1,'example.com')",
        [(device,)] * 100,
    )
    await conn.execute("UPDATE devices SET last_dns_at=now() WHERE id=$1", device)
    assert await conn.fetchval("SELECT count(*) FROM device_blackbox_events") == count
    response = await client.get(f"/api/dev/blackbox/devices/{device}")
    assert response.status_code == 200, response.text
    assert response.json()["data"]["device"]["last_dns_at"]
    chain = (await client.get(f"/api/dev/blackbox/devices/{device}/chain")).json()[
        "data"
    ]["stages"]
    assert next(s for s in chain if s["key"] == "proxy")["status"] == "unknown"
    assert next(s for s in chain if s["key"] == "persistence")["status"] == "confirmed"


async def test_timestamp_ties_pagination_has_no_gaps_or_duplicates(blackbox_db):
    conn, client, device, _ = blackbox_db
    stamp = datetime.now(UTC) - timedelta(hours=1)
    await conn.executemany(
        "INSERT INTO dns_logs(device_id,domain,queried_at) VALUES($1,'example.com',$2)",
        [(device, stamp)] * 13,
    )
    params = {"limit": 4}
    keys = []
    timestamps = []
    while True:
        response = await client.get(
            f"/api/dev/blackbox/devices/{device}/timeline", params=params
        )
        assert response.status_code == 200, response.text
        page = response.json()["data"]
        keys.extend(item["key"] for item in page["items"])
        timestamps.extend(item["occurred_at"] for item in page["items"])
        if not page["next"]:
            break
        params = {"limit": 4, "cursor": page["next"]}
    assert (
        len(keys) == 14 and len(set(keys)) == 14
    )  # 13 DNS + actual finalization event
    assert timestamps == sorted(timestamps, reverse=True)


async def test_metadata_validation_and_state_transition_capture(blackbox_db):
    conn, _, device, _ = blackbox_db
    for metadata in [
        '{"password":"secret"}',
        '{"current":{"secret":"x"}}',
        '{"current":"-----BEGIN PRIVATE KEY-----"}',
        "[]",
        '{"current":"' + ("x" * 257) + '"}',
    ]:
        with pytest.raises(asyncpg.CheckViolationError):
            await conn.execute(
                "INSERT INTO device_blackbox_events(device_id,service,category,event_type,metadata) VALUES($1,'core','dns','dns.failed',$2)",
                device,
                metadata,
            )
    await conn.execute("UPDATE devices SET last_ip='192.0.2.1' WHERE id=$1", device)
    assert (
        await conn.fetchval(
            "SELECT count(*) FROM device_blackbox_events WHERE event_type='network.changed'"
        )
        == 1
    )
    await conn.execute("UPDATE devices SET last_ip='192.0.2.1' WHERE id=$1", device)
    assert (
        await conn.fetchval(
            "SELECT count(*) FROM device_blackbox_events WHERE event_type='network.changed'"
        )
        == 1
    )


async def test_snapshot_is_immutable_and_survives_ledger_cleanup(blackbox_db):
    conn, client, device, _ = blackbox_db
    incident = uuid.uuid4()
    await conn.execute(
        "INSERT INTO incidents(id,device_id,type) VALUES($1,$2,'dns_missing')",
        incident,
        device,
    )
    await conn.execute(
        "INSERT INTO incident_events(incident_id,occurred_at,kind,details) VALUES($1,now(),'decision_snapshot','{\"last_dns_at\":null,\"threshold_seconds\":64800}')",
        incident,
    )
    with pytest.raises(asyncpg.RaiseError):
        await conn.execute("UPDATE incident_events SET details='{}'")
    await conn.execute("UPDATE devices SET last_dns_at=now() WHERE id=$1", device)
    await conn.execute("DELETE FROM device_blackbox_events")
    response = await client.get(
        f"/api/dev/blackbox/devices/{device}/incidents/{incident}"
    )
    assert response.status_code == 200, response.text
    assert response.json()["data"]["snapshots"][0]["details"] == {
        "last_dns_at": None,
        "threshold_seconds": 64800,
    }


async def test_policy_history_append_only_and_device_purge(blackbox_db):
    conn, client, device, student = blackbox_db
    schedule = uuid.uuid4()
    await conn.execute(
        "INSERT INTO schedules(id,student_id,days_of_week,start_time,end_time,timezone) VALUES($1,$2,ARRAY[1,2],'09:00','17:00','Europe/Istanbul')",
        schedule,
        student,
    )
    await conn.execute("DELETE FROM schedules WHERE id=$1", schedule)
    events = await conn.fetch(
        "SELECT event_type,metadata FROM device_blackbox_events WHERE category='policy' ORDER BY id"
    )
    assert [row["event_type"] for row in events] == [
        "schedules.insert",
        "schedules.delete",
    ]
    assert "Europe/Istanbul" in events[0]["metadata"]
    with pytest.raises(asyncpg.RaiseError):
        await conn.execute("UPDATE device_blackbox_events SET metadata='{}'")
    response = await client.get(
        f"/api/dev/blackbox/devices/{device}/diagnostics/policies"
    )
    assert response.status_code == 200, response.text
    await conn.execute("DELETE FROM devices WHERE id=$1", device)
    assert await conn.fetchval("SELECT count(*) FROM device_blackbox_events") == 0


async def test_dns_identity_chain_uses_latest_generated_configuration(blackbox_db):
    conn, client, device, _ = blackbox_db
    for linked in [True, False]:
        await conn.execute(
            "INSERT INTO device_blackbox_events(device_id,service,category,event_type,metadata) VALUES($1,'core','enrollment','profile.generated',jsonb_build_object('identity_linked',$2::bool))",
            device,
            linked,
        )
        response = await client.get(f"/api/dev/blackbox/devices/{device}/chain")
        assert response.status_code == 200, response.text
        stage = next(
            item
            for item in response.json()["data"]["stages"]
            if item["key"] == "identity_link"
        )
        assert stage["status"] == ("confirmed" if linked else "unknown")
