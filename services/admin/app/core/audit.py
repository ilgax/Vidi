"""
Audit trail helper.

Usage in any router:

    from app.core.audit import audit

    await audit(session, actor=teacher, action="token.created",
                target_type="enrollment_token", target_id=str(token.id),
                details={"student_id": str(body.student_id)})
"""

import json
import logging
from typing import Any

from sqlalchemy.ext.asyncio import AsyncSession

from app.models.audit_event import AuditEvent
from app.models.user import User

logger = logging.getLogger(__name__)


async def audit(
    session: AsyncSession,
    *,
    actor: User,
    action: str,
    target_type: str | None = None,
    target_id: str | None = None,
    details: dict[str, Any] | None = None,
) -> None:
    """Write and commit an immutable audit event.

    Commits immediately so the audit row is persisted even if the caller
    committed its own transaction before calling this. A failure here is
    logged but never raised, and a failed audit row is rolled back inside a
    savepoint so it never discards the caller's own pending changes.
    """
    # Read identifiers first: a failed flush expires ORM state, and a lazy
    # reload is not possible from the error path.
    actor_id, actor_role = str(actor.id), actor.role
    savepoint = await session.begin_nested()
    try:
        session.add(
            AuditEvent(
                actor_id=actor_id,
                actor_role=actor_role,
                action=action,
                target_type=target_type,
                target_id=target_id,
                details=json.dumps(details) if details else None,
            )
        )
        await savepoint.commit()
    except Exception:
        logger.exception(
            "Audit write failed: %s %s %s/%s", action, actor_id, target_type, target_id
        )
        # Rolls back only the savepoint, clearing the failed flush while
        # keeping the caller's earlier changes.
        await savepoint.rollback()
        return
    try:
        await session.commit()
        logger.debug("Audit: %s %s %s/%s", action, actor_id, target_type, target_id)
    except Exception:
        logger.exception(
            "Audit commit failed: %s %s %s/%s", action, actor_id, target_type, target_id
        )
        await session.rollback()
