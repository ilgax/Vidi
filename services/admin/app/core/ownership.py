"""Request-scoped teacher ownership gate shared with Core and student transfer.

A teacher request holds a shared lock for its whole duration; a transfer takes
the same key exclusively. A transaction-scoped lock would be released by the
handler's first commit, leaving the rest of the request unprotected.
"""

import logging
import uuid

from sqlalchemy import text
from sqlalchemy.ext.asyncio import AsyncConnection, AsyncSession

logger = logging.getLogger(__name__)

_HELD = "teacher_ownership"


def ownership_key(teacher_id: uuid.UUID) -> str:
    return "vidi-teacher-ownership:" + str(teacher_id)


async def hold_teacher_ownership(session: AsyncSession, teacher_id: uuid.UUID) -> None:
    """Take the shared gate until the request's session is released."""
    if not isinstance(session.bind, AsyncConnection):
        # Sessions that are not pinned to a connection (scripts, test doubles)
        # cannot safely hold a session lock; use the transaction-scoped gate.
        from app.core.student_transfer import lock_teacher_ownership

        await lock_teacher_ownership(session, teacher_id)
        return
    held: set[str] = session.info.setdefault(_HELD, set())
    key = ownership_key(teacher_id)
    if key in held:
        return
    await session.execute(
        text("SELECT pg_advisory_lock_shared(hashtextextended(:key, 0))"),
        {"key": key},
    )
    held.add(key)


async def release_teacher_ownership(
    session: AsyncSession, connection: AsyncConnection
) -> None:
    """Unlock before the connection returns to the pool, or discard it."""
    held: set[str] = session.info.get(_HELD, set())
    if not held:
        return
    try:
        for key in held:
            unlocked = (
                await connection.execute(
                    text("SELECT pg_advisory_unlock_shared(hashtextextended(:key, 0))"),
                    {"key": key},
                )
            ).scalar_one()
            if not unlocked:
                raise RuntimeError("teacher ownership gate was not held")
        await connection.commit()
    except Exception:
        # A pooled connection must never keep a lock; closing the backend
        # releases every session lock it holds.
        logger.exception("Teacher ownership release failed; discarding connection")
        await connection.invalidate()
    finally:
        held.clear()
