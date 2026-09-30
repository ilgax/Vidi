"""Real FK/rollback checks, enabled by VIDI_TEST_POSTGRES_URL (isolated schema)."""

import importlib.util
import json
import os
import re
import uuid
from datetime import UTC, datetime, timedelta
from pathlib import Path
from unittest.mock import AsyncMock, MagicMock

import asyncpg
import pytest
from fastapi import HTTPException
from sqlalchemy import select, text
from sqlalchemy.ext.asyncio import async_sessionmaker, create_async_engine

from app.core.teacher_lifecycle import purge_teacher_data
from app.database import Base
from app.models import (
    Device,
    EnrollmentToken,
    PasskeyChallenge,
    PasskeyCredential,
    User,
    UserFcmToken,
)
from app.routers.dev import TeacherUpdate, update_teacher

ROOT = Path(__file__).resolve().parents[2]


@pytest.fixture
async def lifecycle_db(monkeypatch):
    url = os.getenv("VIDI_TEST_POSTGRES_URL")
    if not url:
        pytest.skip(
            "VIDI_TEST_POSTGRES_URL is required for PostgreSQL lifecycle integration"
        )
    schema = "teacher_lifecycle_" + uuid.uuid4().hex
    connection = await asyncpg.connect(url)
    await connection.execute(f'CREATE SCHEMA "{schema}"')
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
                        table
                        for table in Base.metadata.sorted_tables
                        if not table.name.startswith(
                            ("ios_compliance_", "ios_app_remediation")
                        )
                    ],
                )
            )

            # These Admin tables have no ORM mapper. Use their actual Alembic
            # create_table definitions rather than inventing test FK behavior.
            def extra_tables(sync):
                from alembic.migration import MigrationContext
                from alembic.operations import Operations

                operations = Operations(MigrationContext.configure(sync))
                for filename in [
                    "0a1b2c3d4e5f_add_dns_log_receipts.py",
                    "3d4e5f6a7b8c_t85_user_switches.py",
                ]:
                    path = ROOT / "admin/alembic/versions" / filename
                    spec = importlib.util.spec_from_file_location(
                        "fixture_migration", path
                    )
                    module = importlib.util.module_from_spec(spec)
                    spec.loader.exec_module(module)
                    module.op = MagicMock()
                    module.op.create_table.side_effect = operations.create_table
                    module.upgrade()

            await conn.run_sync(extra_tables)
        await connection.execute(f'SET search_path TO "{schema}"')
        core = ROOT / "core/internal/db"
        for statement in re.findall(
            r"`([^`]+)`", (core / "migrate.go").read_text().split("// MigrateSchema")[0]
        ):
            await connection.execute(statement)
        for filename in ["incidents.sql", "incidents_review.sql", "ios_compliance.sql"]:
            await connection.execute((core / filename).read_text())
        await connection.execute((core / "vpn_resilience.go").read_text().split("`")[1])
        await connection.execute((core / "dns_retry.go").read_text().split("`")[1])
        await connection.execute((core / "app_access.go").read_text().split("`")[1])
        await connection.execute(
            (core / "student_transfer.go").read_text().split("`")[1]
        )
        # Core's teacher responses resolve opaque device references, and incident
        # decisions write snapshots. Exercise the actual Blackbox schema and
        # capture triggers during transfer/purge drills, as production does.
        await connection.execute(
            (
                ROOT / "admin/alembic/versions/f6b7c8d9e0a1_device_blackbox.sql"
            ).read_text(encoding="utf-8")
        )
        await connection.execute((core / "blackbox.sql").read_text(encoding="utf-8"))
        # Core's monitoring decisions share the persistent developer state.
        # Include its real schema and revocation trigger in transfer/purge drills.
        await connection.execute(
            (ROOT / "admin/alembic/versions/62c0e91a4d73_developer_controls.sql").read_text(encoding="utf-8")
        )
        invalidate = AsyncMock()
        monkeypatch.setattr(
            "app.routers.teacher_students._invalidate_core_device_cache", invalidate
        )
        factory = async_sessionmaker(engine, expire_on_commit=False)
        async with factory() as session:
            yield session, factory, invalidate
    finally:
        await engine.dispose()
        await connection.execute(f'DROP SCHEMA "{schema}" CASCADE')
        await connection.close()


async def seed(session, *, students=True, legacy=False):
    dev = User(id=uuid.uuid4(), name="Dev", role="dev", password_hash="test")
    teacher = User(
        id=uuid.uuid4(),
        name="Teacher",
        role="teacher",
        password_hash="test",
        is_active=False,
    )
    session.add(dev)
    await session.flush()
    teacher.created_by = None if legacy else dev.id
    session.add(teacher)
    await session.flush()
    ids = [teacher.id]
    student = device = None
    if students:
        student = User(
            id=uuid.uuid4(),
            name="Student",
            role="student",
            password_hash="test",
            created_by=teacher.id,
        )
        session.add(student)
        await session.flush()
        device = Device(
            id=uuid.uuid4(),
            student_id=student.id,
            platform="android",
            udid="test-device",
        )
        session.add(device)
        await session.flush()
        ids.append(student.id)
        await session.execute(
            text("""
            INSERT INTO schedules(id,student_id,days_of_week,start_time,end_time,timezone)
            VALUES(gen_random_uuid(),:student,ARRAY[1],TIME '09:00',TIME '10:00','UTC')
        """),
            {"student": student.id},
        )
        await session.execute(
            text("""
            INSERT INTO block_rules(id,student_id,created_by,domain,action)
            VALUES(gen_random_uuid(),:student,:teacher,'example.test','block')
        """),
            {"student": student.id, "teacher": teacher.id},
        )
        await session.execute(
            text("""
            INSERT INTO category_policies(id,student_id,created_by,category)
            VALUES(gen_random_uuid(),:student,:teacher,'ads')
        """),
            {"student": student.id, "teacher": teacher.id},
        )
        await session.execute(
            text("""
            INSERT INTO app_block_rules(id,student_id,created_by,package_name,rule_type,mode)
            VALUES(gen_random_uuid(),:student,:teacher,'test.app','always_block','configured')
        """),
            {"student": student.id, "teacher": teacher.id},
        )
        await session.execute(
            text("""
            INSERT INTO student_groups(id,teacher_id,name) VALUES(:group,:teacher,'Test');
        """),
            {"group": teacher.id, "teacher": teacher.id},
        )
        await session.execute(
            text(
                "INSERT INTO student_group_members(group_id,student_id) VALUES(:group,:student)"
            ),
            {"group": teacher.id, "student": student.id},
        )
        session.add(
            EnrollmentToken(
                id=uuid.uuid4(),
                token="test",
                created_at=datetime.now(UTC),
                student_id=student.id,
                created_by=teacher.id,
                device_id=device.id,
                expires_at=datetime.now(UTC) + timedelta(hours=1),
            )
        )
        await session.execute(
            text("""
            INSERT INTO screen_time_requests(id,device_id,requested_by,expires_at,range_start,range_end)
            VALUES(:id,:device,:teacher,now()+interval '1 hour',now(),now())
        """),
            {"id": device.id, "device": device.id, "teacher": teacher.id},
        )
        # Go-owned tables and receipt cleanup (SET NULL / absent FK cases).
        await session.execute(
            text("""
            INSERT INTO incidents(id,dedup_key,type,audience,student_id,device_id,teacher_severity,state,first_seen_at,last_seen_at)
            VALUES(:id,'test','vpn_offline','teacher',:student,:device,'warning','active',now(),now())
        """),
            {"id": device.id, "student": student.id, "device": device.id},
        )
        await session.execute(
            text("INSERT INTO incident_observation_receipts VALUES('test',:id,now())"),
            {"id": device.id},
        )
        await session.execute(
            text(
                "INSERT INTO incident_events(incident_id,kind,occurred_at) VALUES(:id,'test',now())"
            ),
            {"id": device.id},
        )
        await session.execute(
            text("INSERT INTO incident_preferences VALUES(:id,'vpn_offline','{}')"),
            {"id": teacher.id},
        )
        await session.execute(
            text("INSERT INTO incident_user_locales VALUES(:id,'en')"),
            {"id": teacher.id},
        )
        await session.execute(
            text(
                "INSERT INTO vpn_recovery_requests(id,device_id,requested_by,status,requested_at,expires_at) VALUES(:id,:device,:teacher,'requested',now(),now()+interval '1 minute')"
            ),
            {"id": device.id, "device": device.id, "teacher": teacher.id},
        )
        await session.execute(
            text(
                "INSERT INTO dns_log_receipts(device_id,message_id,log_id,queried_at,domain,blocked) VALUES(:id,'test',1,now(),'example.test',false)"
            ),
            {"id": device.id},
        )
        for statement in [
            "INSERT INTO alerts(id,device_id,type,score) VALUES(gen_random_uuid(),:device,'silent',1)",
            "INSERT INTO dns_logs(device_id,domain) VALUES(:device,'example.test')",
            "INSERT INTO browsing_activities(device_id,site,classification,confidence,foreground_package,started_at,dns_query_count) VALUES(:device,'example.test','browsing',1,'test',now(),1)",
            "INSERT INTO app_block_attempts(id,client_event_id,device_id,package_name,reason,attempted_at) VALUES(gen_random_uuid(),gen_random_uuid(),:device,'test','blocked',now())",
            "INSERT INTO screen_time_entries(request_id,package_name,foreground_ms) VALUES(:device,'test',1)",
            "INSERT INTO android_user_switch_events(device_id,client_event_id,background_at,source) VALUES(:device,:device,now(),'broadcast')",
            "INSERT INTO incident_switch_projection(device_id,client_event_id,incident_id) VALUES(:device,:device,:device)",
            "INSERT INTO incident_affected(incident_id,device_id,student_id,first_seen_at) VALUES(:device,:device,:student,now())",
            "INSERT INTO incident_acknowledgements VALUES(:device,:teacher,now())",
            "INSERT INTO incident_mutes(student_id,user_id,until_at,until_monitoring) VALUES(:student,:teacher,now(),false)",
            "INSERT INTO incident_deliveries(id,incident_id,user_id,audience,reason,version) VALUES(1,:device,:teacher,'teacher','test',1)",
            "INSERT INTO incident_delivery_tokens(delivery_id,token_hash) VALUES(1,'test')",
            "INSERT INTO incident_delivery_rejections(delivery_id,token_hash,registration_version) VALUES(1,'test','test')",
            "INSERT INTO mdm_commands(id,device_id,enrollment_id,command_uuid,request_type,purpose,profile_identifier,plist,state) VALUES(:device,:device,'test',:device,'test','','','test','queued')",
            "INSERT INTO mdm_inventory VALUES(:device,'{}',now())",
            "INSERT INTO mdm_profiles(device_id,identifier) VALUES(:device,'test')",
            "INSERT INTO mdm_installed_apps(device_id,bundle_id,name,captured_at) VALUES(:device,'test','test',now())",
            "INSERT INTO mdm_installed_app_inventory VALUES(:device,now())",
            "INSERT INTO mdm_profile_list_inventory VALUES(:device,now())",
            "INSERT INTO repair_tokens(id,device_id,token_hash) VALUES(:device,:device,'test')",
            "INSERT INTO repair_jobs(id,device_id,status) VALUES(:device,:device,'repairing')",
            "INSERT INTO incident_recovery_receipts VALUES(:device,'test')",
            "INSERT INTO ios_native_clients(device_id) VALUES(:device)",
        ]:
            await session.execute(
                text(statement),
                {"device": device.id, "student": student.id, "teacher": teacher.id},
            )
    for user_id in ids:
        session.add(UserFcmToken(id=uuid.uuid4(), user_id=user_id, token=str(user_id)))
        session.add(
            PasskeyCredential(
                user_id=user_id, credential_id=user_id.bytes, public_key=b"test"
            )
        )
        session.add(
            PasskeyChallenge(
                challenge_key=f"reg:{user_id}",
                challenge=b"test",
                expires_at=datetime.now(UTC) + timedelta(minutes=5),
            )
        )
    await session.commit()
    return dev, teacher, student, device


@pytest.mark.parametrize(
    "students,legacy", [(False, False), (False, True), (True, False), (True, True)]
)
async def test_teacher_purge_cascades_real_foreign_keys(lifecycle_db, students, legacy):
    session, _, invalidate = lifecycle_db
    dev, teacher, _student, _device = await seed(
        session, students=students, legacy=legacy
    )
    teacher_id = teacher.id
    await purge_teacher_data(session, dev, teacher_id, students)
    remaining = (await session.execute(select(User.id))).scalars().all()
    assert remaining == [dev.id]
    tables = [
        "devices",
        "user_fcm_tokens",
        "passkey_credentials",
        "passkey_challenges",
        "enrollment_tokens",
        "schedules",
        "block_rules",
        "category_policies",
        "app_block_rules",
        "student_groups",
        "student_group_members",
        "screen_time_requests",
        "incidents",
        "incident_events",
        "incident_preferences",
        "incident_user_locales",
        "incident_observation_receipts",
        "vpn_recovery_requests",
        "dns_retry_requests",
        "dns_log_receipts",
    ]
    tables += [
        "alerts",
        "dns_logs",
        "browsing_activities",
        "app_block_attempts",
        "screen_time_entries",
        "android_user_switch_events",
        "incident_switch_projection",
        "incident_affected",
        "incident_acknowledgements",
        "incident_mutes",
        "incident_deliveries",
        "incident_delivery_tokens",
        "incident_delivery_rejections",
        "mdm_commands",
        "mdm_inventory",
        "mdm_profiles",
        "mdm_installed_apps",
        "mdm_installed_app_inventory",
        "mdm_profile_list_inventory",
        "repair_tokens",
        "repair_jobs",
        "incident_recovery_receipts",
        "ios_native_clients",
    ]
    for table in tables:
        assert (
            await session.execute(text(f"SELECT count(*) FROM {table}"))
        ).scalar_one() == 0, table
    event = (
        await session.execute(
            text(
                "SELECT target_id, details FROM audit_events WHERE action='teacher.purged'"
            )
        )
    ).one()
    assert event.target_id == str(teacher_id)
    assert json.loads(event.details)["students_deleted"] == int(students)
    assert invalidate.await_count == int(students)


async def test_conflict_and_failed_audit_leave_all_rows_intact(lifecycle_db):
    session, _, _ = lifecycle_db
    dev, teacher, student, device = await seed(session)
    teacher_id, student_id, device_id = teacher.id, student.id, device.id
    with pytest.raises(HTTPException) as conflict:
        await purge_teacher_data(session, dev, teacher_id, False)
    assert conflict.value.status_code == 409
    await session.refresh(dev)
    await session.execute(
        text(
            "ALTER TABLE audit_events ADD CONSTRAINT fail_purge CHECK(action <> 'teacher.purged')"
        )
    )
    await session.commit()
    from sqlalchemy.exc import IntegrityError

    with pytest.raises(IntegrityError):
        await purge_teacher_data(session, dev, teacher_id, True)
    assert len((await session.execute(select(User.id))).scalars().all()) == 3
    assert await session.get(User, student_id) is not None
    assert await session.get(Device, device_id) is not None
    assert (
        await session.execute(text("SELECT count(*) FROM dns_log_receipts"))
    ).scalar_one() == 1
    assert (
        await session.execute(text("SELECT count(*) FROM passkey_credentials"))
    ).scalar_one() == 2


async def test_disable_and_reenable_preserve_students_and_owner(lifecycle_db):
    session, _, _ = lifecycle_db
    dev, teacher, student, _ = await seed(session)
    teacher.is_active = True
    teacher.fcm_token = "legacy"
    await session.commit()
    from starlette.requests import Request

    request = Request(
        {
            "type": "http",
            "method": "PUT",
            "path": "/",
            "headers": [],
            "client": ("127.0.0.1", 1),
        }
    )
    await update_teacher.__wrapped__(
        request, teacher.id, TeacherUpdate(is_active=False), dev, session
    )
    assert teacher.created_by == dev.id
    assert not teacher.is_active
    assert teacher.auth_version == 1
    assert teacher.fcm_token is None
    assert (
        await session.execute(
            select(UserFcmToken).where(UserFcmToken.user_id == teacher.id)
        )
    ).scalar_one_or_none() is None
    assert await session.get(User, student.id) is not None
    await update_teacher.__wrapped__(
        request, teacher.id, TeacherUpdate(is_active=True), dev, session
    )
    assert teacher.is_active
    assert (
        await session.execute(
            text("SELECT action FROM audit_events ORDER BY created_at")
        )
    ).scalars().all() == ["teacher.disabled", "teacher.enabled"]


async def test_purge_parent_lock_fences_new_student_inserts(lifecycle_db):
    session, factory, _ = lifecycle_db
    dev, teacher, _, _ = await seed(session, students=False)
    await session.execute(
        select(User.id).where(User.id == teacher.id).with_for_update()
    )
    from sqlalchemy.exc import DBAPIError

    async with factory() as concurrent:
        await concurrent.execute(text("SET LOCAL lock_timeout = '100ms'"))
        with pytest.raises(DBAPIError, match="lock timeout"):
            await concurrent.execute(
                text("""
                INSERT INTO users(id,role,name,password_hash,created_by)
                VALUES(gen_random_uuid(),'student','Concurrent','test',:teacher)
            """),
                {"teacher": teacher.id},
            )
        await concurrent.rollback()
    await purge_teacher_data(session, dev, teacher.id, False)
    assert (await session.execute(select(User.id))).scalars().all() == [dev.id]


@pytest.mark.parametrize("removed", [False, True])
async def test_ios_device_records_require_offboarding_even_when_removed(
    lifecycle_db, removed
):
    session, _, invalidate = lifecycle_db
    dev, teacher, student, device = await seed(session)
    teacher_id, student_id, device_id = teacher.id, student.id, device.id
    device.platform = "ios"
    device.removed_at = datetime.now(UTC) if removed else None
    await session.commit()
    with pytest.raises(HTTPException) as error:
        await purge_teacher_data(session, dev, teacher_id, True)
    assert error.value.detail["code"] == "ios_offboarding_required"
    assert await session.get(User, teacher_id) is not None
    assert await session.get(User, student_id) is not None
    assert await session.get(Device, device_id) is not None
    invalidate.assert_not_awaited()


async def test_failed_audit_keeps_caller_changes(lifecycle_db):
    from app.core.audit import audit

    session, _, _ = lifecycle_db
    dev, teacher, _, _ = await seed(session, students=False)
    teacher_id = teacher.id
    await session.execute(
        text(
            "ALTER TABLE audit_events ADD CONSTRAINT fail_probe CHECK(action <> 'probe.fail')"
        )
    )
    await session.commit()
    teacher.surname = "Kept"
    await audit(session, actor=dev, action="probe.fail")
    await session.commit()
    session.expire_all()
    assert (await session.get(User, teacher_id)).surname == "Kept"
    assert (
        await session.execute(
            text("SELECT count(*) FROM audit_events WHERE action='probe.fail'")
        )
    ).scalar_one() == 0


async def test_teacher_ownership_gate_outlives_request_commits(lifecycle_db):
    from sqlalchemy.ext.asyncio import AsyncSession

    from app.core.ownership import (
        hold_teacher_ownership,
        ownership_key,
        release_teacher_ownership,
    )

    session, _, _ = lifecycle_db
    engine, teacher_id = session.bind, uuid.uuid4()
    probe = text("SELECT pg_try_advisory_lock(hashtextextended(:key, 0))")
    unlock = text("SELECT pg_advisory_unlock(hashtextextended(:key, 0))")
    key = {"key": ownership_key(teacher_id)}
    async with engine.connect() as connection:
        request = AsyncSession(bind=connection, expire_on_commit=False)
        await hold_teacher_ownership(request, teacher_id)
        await request.commit()
        async with engine.connect() as transfer:
            assert (await transfer.execute(probe, key)).scalar_one() is False
        await request.close()
        await release_teacher_ownership(request, connection)
    async with engine.connect() as transfer:
        assert (await transfer.execute(probe, key)).scalar_one() is True
        await transfer.execute(unlock, key)
