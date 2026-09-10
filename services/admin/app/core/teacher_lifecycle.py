"""Teacher purge in the caller's transaction; see docs/teacher-lifecycle.md."""

import json
import uuid

from fastapi import HTTPException
from sqlalchemy import and_, delete, or_, select, text
from sqlalchemy.ext.asyncio import AsyncSession

from app.models.audit_event import AuditEvent
from app.models.device import Device
from app.models.passkey_challenge import PasskeyChallenge
from app.models.user import User


def purgeable_teacher_scope(dev_id: uuid.UUID):
    return and_(
        User.role == "teacher",
        or_(
            User.created_by == dev_id,
            and_(User.created_by.is_(None), User.is_active.is_(False)),
        ),
    )


def lifecycle_event(
    session: AsyncSession,
    dev: User,
    teacher_id: uuid.UUID,
    action: str,
    details: dict | None = None,
) -> None:
    # The best-effort audit() helper commits independently and swallows errors.
    # Lifecycle events must instead succeed together with the mutation.
    session.add(
        AuditEvent(
            actor_id=str(dev.id),
            actor_role=dev.role,
            action=action,
            target_type="user",
            target_id=str(teacher_id),
            details=json.dumps(details) if details is not None else None,
        )
    )


async def purge_teacher_data(
    session: AsyncSession,
    dev: User,
    teacher_id: uuid.UUID,
    cascade_students: bool,
) -> dict:
    from app.routers.teacher_students import _invalidate_core_device_cache

    try:
        teacher = (
            await session.execute(
                select(User)
                .where(User.id == teacher_id, purgeable_teacher_scope(dev.id))
                .with_for_update()
            )
        ).scalar_one_or_none()
        if teacher is None:
            raise HTTPException(404, "Teacher not found")
        if teacher.is_active:
            raise HTTPException(400, "Disable the teacher before purging")

        # The parent FOR UPDATE lock prevents FK-backed new student inserts.
        student_ids = list(
            (
                await session.execute(
                    select(User.id)
                    .where(User.role == "student", User.created_by == teacher_id)
                    .order_by(User.id)
                )
            )
            .scalars()
            .all()
        )
        if student_ids and not cascade_students:
            raise HTTPException(
                409,
                {
                    "code": "teacher_owns_students",
                    "message": "Teacher still owns students; explicit cascading deletion is required",
                    "student_count": len(student_ids),
                },
            )

        for student_id in student_ids:
            # Match Core's student lifecycle lock, before locking device rows.
            await session.execute(
                text("SELECT pg_advisory_xact_lock(hashtextextended(:id, 0))"),
                {"id": str(student_id)},
            )
        if student_ids:
            await session.execute(
                select(User.id).where(User.id.in_(student_ids)).with_for_update()
            )
        devices = list(
            (
                await session.execute(
                    select(Device)
                    .where(Device.student_id.in_(student_ids))
                    .order_by(Device.id)
                    .with_for_update()
                )
            )
            .scalars()
            .all()
        )
        # NanoMDM credentials/queues live in a separate database and cannot be
        # included in this transaction. Complete iOS offboarding first.
        if any(device.platform == "ios" for device in devices):
            raise HTTPException(
                409,
                {
                    "code": "ios_offboarding_required",
                    "message": "Complete iOS offboarding and remove its device records before purging",
                },
            )
        for device in devices:
            await _invalidate_core_device_cache(device.id)

        # Receipts have no device FK; incident receipt FKs use SET NULL.
        # Delete receipts before their identifying parent rows disappear.
        params = {"teacher_id": str(teacher_id)}
        await session.execute(
            text("""
            DELETE FROM dns_log_receipts WHERE device_id IN (
                SELECT d.id FROM devices d JOIN users u ON u.id=d.student_id
                WHERE u.created_by=:teacher_id AND u.role='student')
        """),
            params,
        )
        await session.execute(
            text("""
            DELETE FROM incident_observation_receipts WHERE incident_id IN (
                SELECT i.id FROM incidents i WHERE
                i.student_id IN (SELECT id FROM users WHERE created_by=:teacher_id AND role='student')
                OR i.device_id IN (SELECT d.id FROM devices d JOIN users u ON u.id=d.student_id
                    WHERE u.created_by=:teacher_id AND u.role='student'))
        """),
            params,
        )
        await session.execute(
            text("""
            DELETE FROM incidents WHERE
                student_id IN (SELECT id FROM users WHERE created_by=:teacher_id AND role='student')
                OR device_id IN (SELECT d.id FROM devices d JOIN users u ON u.id=d.student_id
                    WHERE u.created_by=:teacher_id AND u.role='student')
        """),
            params,
        )
        user_ids = [teacher_id, *student_ids]
        await session.execute(
            delete(PasskeyChallenge).where(
                PasskeyChallenge.challenge_key.in_(
                    [f"reg:{user_id}" for user_id in user_ids]
                )
            )
        )
        # Audited schema cascades own all remaining account/device dependents.
        # users.created_by is SET NULL: students MUST be explicitly deleted.
        if student_ids:
            await session.execute(delete(User).where(User.id.in_(student_ids)))
        await session.execute(delete(User).where(User.id == teacher_id))
        lifecycle_event(
            session,
            dev,
            teacher_id,
            "teacher.purged",
            {
                "teacher_id": str(teacher_id),
                "students_deleted": len(student_ids),
                "cascade_students": cascade_students,
            },
        )
        await session.commit()
        return {"purged": str(teacher_id), "students_deleted": len(student_ids)}
    except Exception:
        await session.rollback()
        raise
