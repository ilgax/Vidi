"""Exercise ownership changes and historical cascades on real PostgreSQL."""

import asyncio
import importlib.util
import uuid
from datetime import UTC, datetime
from pathlib import Path

import pytest
from fastapi import HTTPException
from sqlalchemy import select, text

from app.core.permissions import assert_student_owned_by_teacher
from app.core.student_transfer import (
    lock_teacher_ownership,
    transfer_preview,
    transfer_student,
)
from app.core.teacher_lifecycle import purge_teacher_data
from app.models import Device, EnrollmentToken, User
from app.models.app_block import AppBlockRule
from app.models.student_transfer import StudentTransfer
from tests.test_teacher_lifecycle_postgres import (
    lifecycle_db as lifecycle_db,  # noqa: PLC0414 - pytest fixture re-export
)
from tests.test_teacher_lifecycle_postgres import seed


async def test_transfer_migration_retains_audit_on_downgrade_and_reupgrade(
    lifecycle_db,
):
    from alembic.migration import MigrationContext
    from alembic.operations import Operations

    session, _, _ = lifecycle_db
    dev, source, student, _ = await seed(session)
    target = await destination(session)
    path = (
        Path(__file__).resolve().parents[1]
        / "alembic/versions/f5b6c7d8e9a0_student_transfers.py"
    )
    spec = importlib.util.spec_from_file_location("transfer_migration", path)
    migration = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(migration)
    await session.execute(text("DROP TABLE student_transfers"))
    await session.execute(
        text(
            "ALTER TABLE enrollment_tokens ADD CONSTRAINT enrollment_tokens_created_by_fkey FOREIGN KEY(created_by) REFERENCES users(id) ON DELETE CASCADE"
        )
    )
    await session.execute(
        text(
            "ALTER TABLE screen_time_requests ADD CONSTRAINT screen_time_requests_requested_by_fkey FOREIGN KEY(requested_by) REFERENCES users(id) ON DELETE CASCADE"
        )
    )

    def upgrade(sync):
        migration.op = Operations(MigrationContext.configure(sync))
        migration.upgrade()

    connection = await session.connection()
    await connection.run_sync(upgrade)
    await session.commit()
    receipt = await transfer_student(
        session, dev, student.id, source.id, target.id, uuid.uuid4()
    )
    receipt_id = receipt.id

    def replay(sync):
        migration.op = Operations(MigrationContext.configure(sync))
        migration.downgrade()
        migration.upgrade()

    connection = await session.connection()
    await connection.run_sync(replay)
    await session.commit()
    assert (await session.get(StudentTransfer, receipt_id)) is not None
    assert (
        await session.scalar(
            text(
                "SELECT count(*) FROM pg_constraint WHERE connamespace=current_schema()::regnamespace AND conname IN ('enrollment_tokens_created_by_fkey','screen_time_requests_requested_by_fkey')"
            )
        )
        == 0
    )


async def test_transfer_expires_pending_dns_retry_requests(lifecycle_db):
    session, _, _ = lifecycle_db
    dev, source, student, device = await seed(session)
    target = await destination(session)
    await session.execute(
        text(
            """INSERT INTO dns_retry_requests(id,device_id,requested_by,status,requested_at,expires_at)
            VALUES(:id,:device,:teacher,'requested',now(),now()+interval '5 minutes')"""
        ),
        {"id": uuid.uuid4(), "device": device.id, "teacher": source.id},
    )
    await session.commit()
    await transfer_student(
        session, dev, student.id, source.id, target.id, uuid.uuid4()
    )
    assert (
        await session.execute(
            text(
                "SELECT status FROM dns_retry_requests WHERE completed_at IS NOT NULL"
            )
        )
    ).scalar_one() == "expired"


async def destination(session):
    teacher = User(
        id=uuid.uuid4(),
        name="Destination",
        role="teacher",
        password_hash="test",
        is_active=True,
    )
    session.add(teacher)
    await session.commit()
    return teacher


@pytest.mark.parametrize("platform", ["android", "ios"])
async def test_teacher_transfer_preserves_history_after_source_purge(
    lifecycle_db, platform
):
    session, _, _ = lifecycle_db
    dev, source, student, device = await seed(session)
    target = await destination(session)
    device.platform = platform
    await session.commit()
    ids = dev.id, source.id, student.id, device.id, target.id
    request_id = uuid.uuid4()
    result = await transfer_student(
        session, dev, student.id, source.id, target.id, request_id
    )
    assert result.details["device_count"] == 1
    assert result.details["expired_tokens"] == 1
    assert result.details["moved_rules"]["app_block_rules"] == 1
    assert result.reconciled_at is None
    await session.refresh(student)
    assert student.created_by == target.id
    with pytest.raises(HTTPException):
        assert_student_owned_by_teacher(student, source)
    assert_student_owned_by_teacher(student, target)
    replay = await transfer_student(
        session, dev, student.id, source.id, target.id, request_id
    )
    assert replay.id == request_id
    await session.rollback()
    dev = await session.get(User, ids[0])
    await purge_teacher_data(session, dev, ids[1], False)
    assert await session.get(User, ids[2]) is not None
    assert await session.get(Device, ids[3]) is not None
    for table in (
        "enrollment_tokens",
        "screen_time_requests",
        "screen_time_entries",
        "schedules",
        "dns_logs",
        "incidents",
        "vpn_recovery_requests",
        "app_block_rules",
        "category_policies",
        "block_rules",
    ):
        assert (
            await session.execute(text(f"SELECT count(*) FROM {table}"))
        ).scalar_one() == 1, table
    token = (await session.execute(select(EnrollmentToken))).scalar_one()
    assert token.created_by == ids[1]  # Historical issuer survives account deletion.
    assert token.expires_at <= datetime.now(UTC)
    assert (
        await session.execute(text("SELECT status FROM vpn_recovery_requests"))
    ).scalar_one() == "expired"
    assert (
        await session.execute(text("SELECT count(*) FROM student_group_members"))
    ).scalar_one() == 0
    assert (
        await session.execute(text("SELECT count(*) FROM student_transfers"))
    ).scalar_one() == 1


async def test_dev_transfer_keeps_explicit_overrides_and_disabled_student(lifecycle_db):
    session, _, _ = lifecycle_db
    dev, _source, student, _device = await seed(session)
    target = await destination(session)
    student.created_by = dev.id
    student.is_active = False
    await session.execute(
        text("UPDATE app_block_rules SET created_by=:dev"), {"dev": dev.id}
    )
    await session.commit()
    result = await transfer_student(
        session, dev, student.id, dev.id, target.id, uuid.uuid4()
    )
    await session.refresh(student)
    assert not student.is_active
    assert result.details["moved_rules"] == {}
    assert (
        await session.execute(select(AppBlockRule.created_by))
    ).scalar_one() == dev.id


async def test_conflicts_do_not_change_ownership_or_expire_links(lifecycle_db):
    session, _, _ = lifecycle_db
    dev, source, student, _device = await seed(session)
    target = await destination(session)
    rule = (await session.execute(select(AppBlockRule))).scalar_one()
    session.add(
        AppBlockRule(
            created_by=target.id,
            student_id=student.id,
            platform=rule.platform,
            package_name=rule.package_name,
            rule_type=rule.rule_type,
            mode=rule.mode,
        )
    )
    await session.commit()
    student_id, source_id = student.id, source.id
    with pytest.raises(HTTPException, match="conflicting"):
        await transfer_student(
            session, dev, student.id, source.id, target.id, uuid.uuid4()
        )
    assert (await session.get(User, student_id)).created_by == source_id
    assert (
        await session.execute(select(EnrollmentToken.expires_at))
    ).scalar_one() > datetime.now(UTC)
    assert not (await session.execute(select(StudentTransfer))).scalars().all()


async def test_transfer_waits_for_inflight_teacher_request(lifecycle_db):
    session, factory, _ = lifecycle_db
    dev, source, student, _ = await seed(session)
    target = await destination(session)
    args = dev.id, student.id, source.id, target.id
    await session.rollback()
    async with factory() as teacher_request:
        await lock_teacher_ownership(teacher_request, args[2])

        async def move():
            async with factory() as tx:
                actor = await tx.get(User, args[0])
                return await transfer_student(
                    tx, actor, args[1], args[2], args[3], uuid.uuid4()
                )

        task = asyncio.create_task(move())
        try:
            await asyncio.sleep(0.15)
            assert not task.done()
            assert (await teacher_request.get(User, args[1])).created_by == args[2]
            await teacher_request.commit()
            await asyncio.wait_for(task, 5)
        finally:
            if not task.done():
                task.cancel()
                await asyncio.gather(task, return_exceptions=True)
    assert (
        await session.execute(select(User.created_by).where(User.id == args[1]))
    ).scalar_one() == args[3]


@pytest.mark.parametrize("same_request", [False, True])
async def test_simultaneous_transfers_commit_one_ownership_change(
    lifecycle_db, same_request
):
    session, factory, _ = lifecycle_db
    dev, source, student, device = await seed(session)
    first_target = await destination(session)
    second_target = first_target if same_request else await destination(session)
    target_ids = first_target.id, second_target.id
    ids = dev.id, source.id, student.id, device.id
    revision = await session.scalar(
        text("SELECT app_block_policy_revision FROM devices WHERE id=:id"),
        {"id": ids[3]},
    )
    await session.rollback()
    request = uuid.uuid4()
    ready = asyncio.Barrier(2)

    async def move(target, request_id):
        async with factory() as tx:
            actor = await tx.get(User, ids[0])
            await asyncio.wait_for(ready.wait(), 10)
            try:
                result = await transfer_student(
                    tx, actor, ids[2], ids[1], target, request_id
                )
                return result.id, result.destination_id
            except HTTPException as error:
                return error

    tasks = [
        asyncio.create_task(move(target_ids[0], request)),
        asyncio.create_task(
            move(target_ids[1], request if same_request else uuid.uuid4())
        ),
    ]
    try:
        results = await asyncio.wait_for(asyncio.gather(*tasks), 15)
    finally:
        for task in tasks:
            if not task.done():
                task.cancel()
        await asyncio.gather(*tasks, return_exceptions=True)
    successes = [value for value in results if isinstance(value, tuple)]
    conflicts = [value for value in results if isinstance(value, HTTPException)]
    assert len(successes) == (2 if same_request else 1)
    assert len(conflicts) == (0 if same_request else 1)
    assert all(error.status_code == 409 for error in conflicts)
    assert len(set(successes)) == 1
    assert (
        await session.scalar(select(User.created_by).where(User.id == ids[2]))
        == successes[0][1]
    )
    assert await session.scalar(text("SELECT count(*) FROM student_transfers")) == 1
    assert (
        await session.scalar(
            text("SELECT count(*) FROM audit_events WHERE action='student.transferred'")
        )
        == 1
    )
    assert (
        await session.scalar(
            text("SELECT app_block_policy_revision FROM devices WHERE id=:id"),
            {"id": ids[3]},
        )
        == revision + 1
    )


@pytest.mark.parametrize(
    "change", ["source_policy", "destination_policy", "android", "ios"]
)
async def test_changed_policy_or_enrollment_requires_another_transfer_review(
    lifecycle_db, change
):
    session, factory, _ = lifecycle_db
    dev, source, student, _ = await seed(session)
    target = await destination(session)
    ids = dev.id, source.id, student.id, target.id
    preview = await transfer_preview(session, ids[2], ids[1], ids[3])
    expires = await session.scalar(select(EnrollmentToken.expires_at))
    await session.rollback()
    async with factory() as update:
        if change == "source_policy":
            rule = await update.scalar(select(AppBlockRule))
            rule.package_name = "changed.app"
        elif change == "destination_policy":
            update.add(
                AppBlockRule(
                    created_by=ids[3],
                    student_id=None,
                    package_name="destination.app",
                    rule_type="always_block",
                    mode="configured",
                )
            )
        else:
            update.add(
                Device(
                    id=uuid.uuid4(),
                    student_id=ids[2],
                    platform=change,
                    udid="enrolled-after-review-" + change,
                )
            )
        await update.commit()
    # Use a fresh request session, as the HTTP endpoint does. The browser still
    # carries its original reviewed revision across the concurrent change.
    async with factory() as admission:
        actor = await admission.get(User, ids[0])
        request = uuid.uuid4()
        with pytest.raises(
            HTTPException, match="review the transfer again"
        ) as rejected:
            await transfer_student(
                admission,
                actor,
                ids[2],
                ids[1],
                ids[3],
                request,
                preview_revision=preview["revision"],
            )
        assert rejected.value.status_code == 409
        assert (
            await admission.scalar(select(User.created_by).where(User.id == ids[2]))
            == ids[1]
        )
        assert await admission.scalar(select(EnrollmentToken.expires_at)) == expires
        assert (
            await admission.scalar(text("SELECT count(*) FROM student_transfers")) == 0
        )
        refreshed = await transfer_preview(admission, ids[2], ids[1], ids[3])
        actor = await admission.get(User, ids[0])
        result = await transfer_student(
            admission,
            actor,
            ids[2],
            ids[1],
            ids[3],
            request,
            preview_revision=refreshed["revision"],
        )
        assert result.details["device_count"] == (
            2 if change in {"android", "ios"} else 1
        )
