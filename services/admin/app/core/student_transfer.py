"""Atomic ownership transfer with a durable Core reconciliation receipt."""

import hashlib
import json
import uuid
from datetime import UTC, datetime
from typing import cast

from fastapi import HTTPException
from sqlalchemy import delete, or_, select, text
from sqlalchemy.ext.asyncio import AsyncSession

from app.core.ownership import ownership_key
from app.core.teacher_lifecycle import lifecycle_event
from app.models.app_block import AppBlockRule
from app.models.block_rule import BlockRule
from app.models.category_policy import CategoryPolicy
from app.models.device import Device
from app.models.enrollment_token import EnrollmentToken
from app.models.student_group import StudentGroup, StudentGroupMember
from app.models.student_transfer import StudentTransfer
from app.models.user import User


async def lock_teacher_ownership(
    session: AsyncSession, teacher_id: uuid.UUID, *, exclusive=False
):
    function = "pg_advisory_xact_lock" if exclusive else "pg_advisory_xact_lock_shared"
    await session.execute(
        text(f"SELECT {function}(hashtextextended(:key, 0))"),
        {"key": ownership_key(teacher_id)},
    )


def transfer_fingerprint(student_id, source_id, destination_id, group_id):
    return hashlib.sha256(
        json.dumps(
            [
                str(value) if value else None
                for value in (student_id, source_id, destination_id, group_id)
            ]
        ).encode()
    ).hexdigest()


async def transfer_preview(session, student_id, source_id, destination_id):
    """Return the complete applicable policy inputs, with a revision for admission."""
    policies = []
    for model in (BlockRule, CategoryPolicy, AppBlockRule):
        rows = (
            await session.execute(
                select(model, User.role)
                .join(User, model.created_by == User.id)
                .where(
                    or_(model.student_id == student_id, model.student_id.is_(None)),
                    or_(
                        model.created_by.in_([source_id, destination_id]),
                        User.role == "dev",
                    ),
                )
                .order_by(model.id)
            )
        ).all()
        for rule, role in rows:
            # Application defaults are scoped to their owner; only explicit
            # student/device developer overrides survive a change of owner.
            if (
                model is AppBlockRule
                and role == "dev"
                and rule.student_id is None
                and rule.created_by != source_id
            ):
                continue
            values = {
                column.name: getattr(rule, column.name)
                for column in model.__table__.columns
            }
            values = json.loads(json.dumps(values, default=str))
            category = (
                "developer"
                if role == "dev"
                else (
                    "student"
                    if rule.student_id
                    else (
                        "source_defaults"
                        if rule.created_by == source_id
                        else "destination_defaults"
                    )
                )
            )
            if model is AppBlockRule and role == "dev" and rule.student_id is None:
                category = "source_defaults"
            policies.append(
                {"kind": model.__tablename__, "scope": category, "values": values}
            )
    devices = (
        await session.execute(
            select(Device.id, Device.platform, Device.removed_at)
            .where(Device.student_id == student_id)
            .order_by(Device.id)
        )
    ).all()
    preview = {
        "source_id": str(source_id),
        "destination_id": str(destination_id),
        "student_id": str(student_id),
        "devices": [
            {
                "id": str(row.id),
                "platform": row.platform,
                "enrolled": row.removed_at is None,
            }
            for row in devices
        ],
        "policies": policies,
    }
    preview["revision"] = hashlib.sha256(
        json.dumps(preview, sort_keys=True).encode()
    ).hexdigest()
    return preview


async def transfer_student(
    session: AsyncSession,
    actor: User,
    student_id: uuid.UUID,
    source_id: uuid.UUID,
    destination_id: uuid.UUID,
    request_id: uuid.UUID,
    group_id: uuid.UUID | None = None,
    preview_revision: str | None = None,
):
    if actor.role != "dev":
        raise HTTPException(403, "Developer access required")
    if source_id == destination_id:
        raise HTTPException(409, "Student is already assigned to this teacher")
    fingerprint = transfer_fingerprint(student_id, source_id, destination_id, group_id)
    try:
        # Admission and teacher API readers share these gates across Admin and Core.
        # No ownership-sensitive request may carry an old authorization across commit.
        for teacher_id in sorted({source_id, destination_id}, key=str):
            await lock_teacher_ownership(session, teacher_id, exclusive=True)
        existing = await session.get(StudentTransfer, request_id)
        if existing:
            if existing.fingerprint != fingerprint or existing.actor_id != actor.id:
                raise HTTPException(409, "Request identity belongs to another transfer")
            return existing
        teachers = {
            user.id: user
            for user in (
                await session.execute(
                    select(User)
                    .where(User.id.in_([source_id, destination_id]))
                    .order_by(User.id)
                    .with_for_update()
                )
            ).scalars()
        }
        destination = teachers.get(destination_id)
        if (
            destination is None
            or destination.role != "teacher"
            or not destination.is_active
        ):
            raise HTTPException(409, "Destination must be an active teacher")
        source = teachers.get(source_id)
        if source is None or source.role not in {"teacher", "dev"}:
            raise HTTPException(409, "Current owner is unavailable")
        await session.execute(
            text("SELECT pg_advisory_xact_lock(hashtextextended(:id,0))"),
            {"id": str(student_id)},
        )
        student = (
            await session.execute(
                select(User)
                .where(User.id == student_id, User.role == "student")
                .with_for_update()
            )
        ).scalar_one_or_none()
        if student is None:
            raise HTTPException(404, "Student not found")
        if student.created_by != source_id:
            raise HTTPException(
                409, "Student ownership changed; refresh before transferring"
            )
        preview = await transfer_preview(session, student_id, source_id, destination_id)
        if preview_revision is not None and preview["revision"] != preview_revision:
            raise HTTPException(
                409, "Policies or devices changed; review the transfer again"
            )
        devices = list(
            (
                await session.execute(
                    select(Device)
                    .where(Device.student_id == student_id)
                    .order_by(Device.id)
                    .with_for_update()
                )
            ).scalars()
        )
        if group_id:
            group = (
                await session.execute(
                    select(StudentGroup)
                    .where(
                        StudentGroup.id == group_id,
                        StudentGroup.teacher_id == destination_id,
                    )
                    .with_for_update()
                )
            ).scalar_one_or_none()
            if group is None:
                raise HTTPException(
                    409, "Choose a group owned by the destination teacher"
                )

        moved = {}
        if source.role != "dev":
            for model in (BlockRule, CategoryPolicy, AppBlockRule):
                rules = list(
                    (
                        await session.execute(
                            select(model)
                            .where(
                                model.student_id == student_id,
                                model.created_by == source_id,
                            )
                            .with_for_update()
                        )
                    ).scalars()
                )
                # Moving back to a previous teacher can collide with old stored rules.
                # Refuse before changing anything rather than silently losing policy.
                destination_rules = list(
                    (
                        await session.execute(
                            select(model)
                            .where(
                                model.student_id == student_id,
                                model.created_by == destination_id,
                            )
                            .with_for_update()
                        )
                    ).scalars()
                )

                def key(rule, model=model):
                    if model is BlockRule:
                        return (rule.domain,)
                    if model is CategoryPolicy:
                        return (rule.category,)
                    return (
                        rule.platform,
                        rule.package_name,
                        rule.rule_type,
                        rule.device_id,
                    )

                if {key(rule) for rule in rules} & {
                    key(rule) for rule in destination_rules
                }:
                    raise HTTPException(
                        409,
                        "Destination has conflicting student rules; resolve them before transfer",
                    )
                for rule in rules:
                    # SQLAlchemy infers Base for the mixed model loop; each
                    # query above returns one of these ownership-scoped rules.
                    cast(
                        BlockRule | CategoryPolicy | AppBlockRule, rule
                    ).created_by = destination_id
                moved[model.__tablename__] = len(rules)

        now = datetime.now(UTC)
        tokens = list(
            (
                await session.execute(
                    select(EnrollmentToken)
                    .where(EnrollmentToken.student_id == student_id)
                    .with_for_update()
                )
            ).scalars()
        )
        expired = 0
        for token in tokens:
            if token.used_at is None and token.expires_at > now:
                token.expires_at = now
                expired += 1
            # Original issuer is historical evidence. Creator references no
            # longer cascade when a former teacher is purged.
        await session.execute(
            delete(StudentGroupMember).where(
                StudentGroupMember.student_id == student_id
            )
        )
        if group_id:
            session.add(StudentGroupMember(group_id=group_id, student_id=student_id))
        student.created_by = destination_id
        # Revoke the previous teacher's pending authority, without replaying commands
        # already delivered or resetting established device protection state.
        await session.execute(
            text("""UPDATE vpn_recovery_requests SET status='expired',completed_at=:now
            WHERE device_id IN (SELECT id FROM devices WHERE student_id=:student)
            AND requested_by=:source AND status='requested'"""),
            {"now": now, "student": student_id, "source": source_id},
        )
        await session.execute(
            text("""UPDATE dns_retry_requests SET status='expired',completed_at=:now
            WHERE device_id IN (SELECT id FROM devices WHERE student_id=:student)
            AND requested_by=:source AND completed_at IS NULL"""),
            {"now": now, "student": student_id, "source": source_id},
        )
        await session.execute(
            text("""UPDATE app_access_requests SET responsible_teacher_id=:destination,
            status=CASE WHEN status='pending' THEN 'cancelled' ELSE status END,
            resolved_at=CASE WHEN status='pending' THEN :now ELSE resolved_at END
            WHERE student_id=:student AND responsible_teacher_id=:source"""),
            {
                "destination": destination_id,
                "source": source_id,
                "now": now,
                "student": student_id,
            },
        )
        await session.execute(
            text("""UPDATE devices SET app_block_policy_revision=app_block_policy_revision+1
            WHERE student_id=:student"""),
            {"student": student_id},
        )
        record = StudentTransfer(
            id=request_id,
            actor_id=actor.id,
            student_id=student_id,
            source_id=source_id,
            destination_id=destination_id,
            fingerprint=fingerprint,
            details={
                "device_count": len(devices),
                "expired_tokens": expired,
                "moved_rules": moved,
                "policy_before_transfer": preview,
                "destination_group_id": str(group_id) if group_id else None,
            },
            created_at=now,
        )
        session.add(record)
        lifecycle_event(
            session,
            actor,
            student_id,
            "student.transferred",
            {
                "transfer_id": str(request_id),
                "source_id": str(source_id),
                "destination_id": str(destination_id),
                "student_id": str(student_id),
                **record.details,
            },
        )
        await session.commit()
        return record
    except Exception:
        await session.rollback()
        raise
