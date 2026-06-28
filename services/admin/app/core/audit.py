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
    """Write and flush an immutable audit event.

    Commits immediately so the audit row is persisted even if the caller
    committed its own transaction before calling this. A failure here is
    logged but never raised — a missing audit table must not break the
    happy path.
    """
    try:
        session.add(
            AuditEvent(
                actor_id=str(actor.id),
                actor_role=actor.role,
                action=action,
                target_type=target_type,
                target_id=target_id,
                details=json.dumps(details) if details else None,
            )
        )
        await session.commit()
        logger.debug("Audit: %s %s %s/%s", action, actor.id, target_type, target_id)
    except Exception:
        logger.exception(
            "Audit write failed: %s %s %s/%s", action, actor.id, target_type, target_id
        )
        await session.rollback()
