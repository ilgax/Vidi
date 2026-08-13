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


def upgrade() -> None:
    op.add_column(
        "devices",
        sa.Column("removed_at", sa.DateTime(timezone=True), nullable=True),
    )
    op.create_index("ix_devices_removed_at", "devices", ["removed_at"])

    # Prefer the first terminal removal alert because it records the closest
    # available removal-time evidence. Older rows may not have that alert, so
    # fall back to the last known contact, enrollment time, and finally the
    # migration transaction time. This is a deterministic backfill per row and
    # does not change device IDs or any historical child records.
    op.execute(
        sa.text(
            """
            UPDATE devices AS d
            SET removed_at = COALESCE(
                (
                    SELECT MIN(a.triggered_at)
                    FROM alerts AS a
                    WHERE a.device_id = d.id
                      AND a.type = 'removed'
                ),
                d.last_management_checkin,
                d.last_checkin,
                d.enrolled_at,
                CURRENT_TIMESTAMP
            )
            WHERE d.status = 'removed'
              AND d.removed_at IS NULL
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
