"""Exercise the real migration, token issuance and snapshot write fence."""

import importlib.util
import uuid
from pathlib import Path

import pytest
from sqlalchemy import text
from sqlalchemy.exc import DBAPIError
from starlette.requests import Request

from app.core.ios_dns import current_ios_dns
from app.models.enrollment_token import EnrollmentToken
from app.routers.dev import save_ios_dns_configuration
from app.routers.teacher_tokens import create_token
from app.schemas.ios_dns import IOSDNSConfig
from app.schemas.token import TokenCreate
from tests.test_teacher_lifecycle_postgres import (
    lifecycle_db as lifecycle_db,  # noqa: PLC0414
)
from tests.test_teacher_lifecycle_postgres import seed


async def test_ios_dns_migration_and_frozen_tokens(lifecycle_db, monkeypatch):
    from alembic.migration import MigrationContext
    from alembic.operations import Operations

    session, _, _ = lifecycle_db
    dev, teacher, student, device = await seed(session)
    teacher.is_active = True
    await session.commit()
    device_id = device.id
    # Start from the previous schema while retaining real legacy rows.
    for column in ("target_platform", "ios_dns_config", "ios_dns_source"):
        await session.execute(
            text(f"ALTER TABLE enrollment_tokens DROP COLUMN {column}")
        )
    await session.execute(text("ALTER TABLE devices DROP COLUMN ios_dns_config"))
    path = (
        Path(__file__).resolve().parents[1]
        / "alembic/versions/f6c7d8e9a0b1_ios_dns_runtime.py"
    )
    spec = importlib.util.spec_from_file_location("ios_dns_migration", path)
    migration = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(migration)
    monkeypatch.setenv("MDM_SERVER_URL", "https://migration.example.test")

    def upgrade(sync):
        migration.op = Operations(MigrationContext.configure(sync))
        migration.upgrade()

    connection = await session.connection()
    await connection.run_sync(upgrade)
    await session.commit()
    legacy = (
        await session.execute(
            text(
                "SELECT target_platform, ios_dns_source, ios_dns_config FROM enrollment_tokens"
            )
        )
    ).one()
    assert legacy.target_platform is None
    assert legacy.ios_dns_source == "legacy"
    assert legacy.ios_dns_config["server_addresses"] == ["23.94.105.198"]
    assert (
        legacy.ios_dns_config["server_url"]
        == "https://migration.example.test/dns-query"
    )
    assert (await current_ios_dns(session)).auth_mode == "mtls_legacy"
    assert (
        await session.scalar(
            text("SELECT ios_dns_config FROM devices WHERE id=:id"), {"id": device_id}
        )
        is None
    )
    request = Request(
        {
            "type": "http",
            "method": "POST",
            "path": "/api/teacher/tokens",
            "headers": [],
            "client": ("127.0.0.1", 1234),
        }
    )

    async def issue(platform, custom=None):
        return (
            await create_token.__wrapped__(
                request,
                TokenCreate(
                    student_id=student.id,
                    target_platform=platform,
                    ios_dns_config=custom,
                ),
                dev if custom is not None else teacher,
                session,
            )
        ).data

    first = await issue("ios")
    android = await issue("android")
    assert android.ios_dns_config is None
    assert first.ios_dns_config.server_addresses == ["23.94.105.198"]
    revised = IOSDNSConfig(
        server_addresses=None, on_demand_action=None, allow_failover=False
    )
    await save_ios_dns_configuration(revised, dev, session)
    second = await issue("ios")
    custom = await issue(
        "ios", IOSDNSConfig(supplemental_match_domains=["*.example.com"])
    )
    first_row = await session.get(EnrollmentToken, first.id)
    assert first_row.ios_dns_config == first.ios_dns_config.model_dump()
    assert second.ios_dns_config.server_addresses is None
    assert second.ios_dns_config.allow_failover is False
    assert custom.ios_dns_source == "custom"
    assert custom.ios_dns_config.supplemental_match_domains == ["*.example.com"]
    # Even an accidental future UPDATE cannot retarget an already-issued token.
    for assignment in (
        "ios_dns_config = '{}'::jsonb",
        "target_platform = 'android'",
        "ios_dns_source = 'custom'",
    ):
        with pytest.raises(DBAPIError):
            async with session.begin_nested():
                await session.execute(
                    text(f"UPDATE enrollment_tokens SET {assignment} WHERE id=:id"),
                    {"id": first.id},
                )
    # Identity reservation and normal consumption fields remain writable.
    await session.execute(
        text(
            "UPDATE enrollment_tokens SET pre_device_id=:pre, reserved_at=now() WHERE id=:id"
        ),
        {"pre": uuid.uuid4(), "id": first.id},
    )
    await session.commit()
    # Schema constraints prevent new invalid combinations and NULL loopholes.
    for platform, config, source in [
        ("android", "{}", None),
        ("ios", None, "default"),
        (None, None, None),
        ("windows", None, None),
    ]:
        with pytest.raises(DBAPIError):
            async with session.begin_nested():
                await session.execute(
                    text("""INSERT INTO enrollment_tokens
                    (id,token,student_id,created_by,created_at,expires_at,target_platform,ios_dns_config,ios_dns_source)
                    VALUES (:id,:token,:student,:teacher,now(),now()+interval '15 minutes',:platform,CAST(:config AS jsonb),:source)"""),
                    {
                        "id": uuid.uuid4(),
                        "token": uuid.uuid4().hex,
                        "student": student.id,
                        "teacher": teacher.id,
                        "platform": platform,
                        "config": config,
                        "source": source,
                    },
                )

    def replay(sync):
        migration.op = Operations(MigrationContext.configure(sync))
        migration.downgrade()
        migration.upgrade()

    connection = await session.connection()
    await connection.run_sync(replay)
    await session.commit()
    assert (
        await session.scalar(
            text("SELECT count(*) FROM devices WHERE id=:id"), {"id": device_id}
        )
        == 1
    )
