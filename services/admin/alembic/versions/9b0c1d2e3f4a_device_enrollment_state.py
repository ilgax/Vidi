"""add canonical device enrollment state

Revision ID: 9b0c1d2e3f4a
Revises: f0e1d2c3b4a5
Create Date: 2026-08-13

Phase 1 of the device-state migration. ``devices.status`` is intentionally
retained for rollback compatibility with binaries that still select the
column. New code must use ``removed_at`` for enrollment semantics. The legacy
column may be dropped only after the rollback target also understands
``removed_at``.
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "9b0c1d2e3f4a"
down_revision: str | None = "f0e1d2c3b4a5"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


# Backfill only rows that are still marked removed in the legacy schema. The
# correlated lookups preserve the most recent lifecycle: an open removed
# alert wins, with the oldest duplicate open alert treated as canonical. If
# there is no open alert, the latest historical removal is the best evidence.
BACKFILL_SQL = """
UPDATE devices AS d
SET removed_at = COALESCE(
    (
        SELECT a.triggered_at
        FROM alerts AS a
        WHERE a.device_id = d.id
          AND a.type = 'removed'
          AND a.resolved_at IS NULL
        ORDER BY a.triggered_at ASC, a.id ASC
        LIMIT 1
    ),
    (
        SELECT a.triggered_at
        FROM alerts AS a
        WHERE a.device_id = d.id
          AND a.type = 'removed'
        ORDER BY a.triggered_at DESC, a.id DESC
        LIMIT 1
    ),
    d.last_management_checkin,
    d.last_checkin,
    d.enrolled_at,
    CURRENT_TIMESTAMP
)
WHERE d.status = 'removed'
  AND d.removed_at IS NULL
"""


def upgrade() -> None:
    op.add_column(
        "devices",
        sa.Column("removed_at", sa.DateTime(timezone=True), nullable=True),
    )
    op.create_index("ix_devices_removed_at", "devices", ["removed_at"])

    op.execute(sa.text(BACKFILL_SQL))
    # Normalize the retained rollback mirror once during migration. After
    # this point, application transitions maintain the same invariant: NULL
    # removed_at mirrors active and non-NULL removed_at mirrors removed.
    op.execute(
        sa.text(
            """
            UPDATE devices
            SET status = CASE WHEN removed_at IS NULL THEN 'active' ELSE 'removed' END
            WHERE status IS DISTINCT FROM CASE
                WHEN removed_at IS NULL THEN 'active' ELSE 'removed'
            END
            """
        )
    )
    op.execute(
        sa.text(
            "COMMENT ON COLUMN devices.status IS "
            "'DEPRECATED: rollback-only compatibility column; use removed_at for enrollment and alerts/timestamps for health and risk.'"
        )
    )
    op.execute(
        sa.text(
            "COMMENT ON COLUMN devices.removed_at IS "
            "'Canonical enrollment removal timestamp. NULL means enrolled.'"
        )
    )


def downgrade() -> None:
    op.drop_index("ix_devices_removed_at", table_name="devices")
    op.drop_column("devices", "removed_at")
