"""Actual Admin ownership changes consumed by Core's device/teacher handlers."""

import asyncio
import json
import os
import uuid
from datetime import UTC, datetime

import pytest
from sqlalchemy import delete, select, text
from starlette.requests import Request

from app.core.ios_dns import snapshot_ios_dns
from app.core.student_transfer import transfer_preview, transfer_student
from app.core.teacher_lifecycle import purge_teacher_data
from app.models import EnrollmentToken
from app.models.app_block import AppBlockRule
from app.routers.teacher_tokens import create_token
from app.schemas.ios_dns import IOSDNSConfig
from app.schemas.token import TokenCreate
from tests.test_student_transfer_postgres import destination
from tests.test_teacher_lifecycle_postgres import (
    lifecycle_db as lifecycle_db,  # noqa: PLC0414 -- reuse the real isolated schema
)
from tests.test_teacher_lifecycle_postgres import seed


@pytest.mark.parametrize("platform", ["android", "ios"])
@pytest.mark.parametrize("source_role", ["teacher", "dev"])
@pytest.mark.parametrize("race", [False, True], ids=["settled", "inflight-enrollment"])
async def test_transfer_consumed_by_core_enrollment_policy_and_authorization(
    lifecycle_db, platform, source_role, race
):
    executable = os.environ.get("VIDI_TRANSFER_CORE_PROBE")
    if not executable:
        pytest.skip(
            "Build Core integration test binary and set VIDI_TRANSFER_CORE_PROBE"
        )
    session, _, _ = lifecycle_db
    dev, teacher, student, device = await seed(session)
    teacher.is_active = True
    source = dev if source_role == "dev" else teacher
    student.created_by = source.id
    target = await destination(session)
    device.platform = platform
    await session.execute(delete(AppBlockRule))
    # The lifecycle seed contains an unrelated delivery with an explicit serial
    # ID and provider receipts. Start this delivery drill with an empty queue.
    await session.execute(text("DELETE FROM incident_deliveries"))
    await session.execute(text("DELETE FROM user_fcm_tokens"))
    # Core's incident engine reads the setting provisioned at application startup.
    await session.execute(
        text("INSERT INTO system_settings(key,value) VALUES('maintenance_mode','false')")
    )
    for owner, package, student_id in [
        (source.id, "com.fixture.source", None),
        (target.id, "com.fixture.destination", None),
        (source.id, "com.fixture.student", student.id),
        (dev.id, "com.fixture.override", student.id),
    ]:
        session.add(
            AppBlockRule(
                created_by=owner,
                platform=platform,
                package_name=package,
                rule_type="always_block",
                mode="configured",
                student_id=student_id,
            )
        )
    await session.execute(text("INSERT INTO system_settings(key,value) VALUES('ios_dns_payload', :value)"),
                          {"value": json.dumps(IOSDNSConfig().model_dump())})
    old_token = (await session.scalars(select(EnrollmentToken))).one()
    old_token.ios_dns_config = snapshot_ios_dns(IOSDNSConfig()).model_dump()
    old_token.ios_dns_source = "legacy"
    old_token.pre_device_id = uuid.uuid4()
    old_token.identity_p12 = b"fixture-identity-not-a-real-certificate"
    old_token.created_by = source.id
    old_token.reserved_at = datetime.now(UTC)
    await session.commit()
    schema = await session.scalar(text("SELECT current_schema()"))
    initial_revision = await session.scalar(
        text("SELECT app_block_policy_revision FROM devices WHERE id=:id"),
        {"id": device.id},
    )
    await session.commit()

    async def probe(phase, fresh_token=""):
        value = {
            "Schema": schema,
            "Phase": phase,
            "Platform": platform,
            "SourceRole": source_role,
            "Source": str(source.id),
            "Destination": str(target.id),
            "Student": str(student.id),
            "Device": str(device.id),
            "FreshToken": fresh_token,
            "Revision": initial_revision + (phase != "before"),
            "Packages": [
                "com.fixture.student",
                "com.fixture.override",
                "com.fixture.source"
                if phase == "before"
                else "com.fixture.destination",
            ],
        }
        process = await asyncio.create_subprocess_exec(
            executable,
            "-test.run=^TestStudentTransferApplicationProbe$",
            "-test.v",
            env={**os.environ, "VIDI_TRANSFER_PROBE": json.dumps(value)},
            stdout=asyncio.subprocess.PIPE,
            stderr=asyncio.subprocess.STDOUT,
        )
        try:
            output, _ = await asyncio.wait_for(process.communicate(), timeout=40)
        except TimeoutError:
            process.kill()
            await process.communicate()
            raise
        assert process.returncode == 0, output.decode(errors="replace")

    await probe("before")
    review = await transfer_preview(session, student.id, source.id, target.id)
    enrollment = None
    try:
        if race:
            # Pause after the transfer's student locks. Enrollment must wait
            # without holding a token needed by the ownership transaction.
            await session.execute(
                text("SELECT pg_advisory_xact_lock(hashtextextended(:id,0))"),
                {"id": str(student.id)},
            )
            await session.execute(
                text("SELECT id FROM users WHERE id=:id FOR UPDATE"), {"id": student.id}
            )
            enrollment = asyncio.create_task(probe("race"))
            for _ in range(200):
                await session.execute(text("SELECT pg_stat_clear_snapshot()"))
                waiting = await session.scalar(
                    text(
                        "SELECT count(*) FROM pg_stat_activity WHERE application_name=:name AND wait_event_type='Lock'"
                    ),
                    {"name": schema},
                )
                if waiting:
                    break
                if enrollment.done():
                    await enrollment
                    pytest.fail("Enrollment completed while the student lock was held")
                await asyncio.sleep(0.025)
            else:
                pytest.fail("Enrollment did not reach the expected lock boundary")
            await session.execute(
                text(
                    "SELECT id FROM enrollment_tokens WHERE student_id=:id FOR UPDATE NOWAIT"
                ),
                {"id": student.id},
            )
        await transfer_student(
            session,
            dev,
            student.id,
            source.id,
            target.id,
            uuid.uuid4(),
            preview_revision=review["revision"],
        )
    finally:
        if enrollment is not None:
            await session.rollback()
            await enrollment
    request = Request(
        {
            "type": "http",
            "method": "POST",
            "path": "/api/teacher/tokens",
            "headers": [],
            "client": ("127.0.0.1", 1234),
        }
    )
    response = await create_token.__wrapped__(
        request, TokenCreate(student_id=student.id, target_platform=platform), target, session
    )
    token = await session.get(EnrollmentToken, response.data.id)
    token.pre_device_id = uuid.uuid4()
    token.identity_p12 = b"fixture-identity-not-a-real-certificate"
    await session.commit()
    await probe("transferred", token.token)
    if source_role == "teacher":
        source.is_active = False
        await session.commit()
        await purge_teacher_data(session, dev, source.id, False)
        await probe("purged")
    await session.refresh(device)
    assert device.removed_at is None
    assert device.student_id == student.id
