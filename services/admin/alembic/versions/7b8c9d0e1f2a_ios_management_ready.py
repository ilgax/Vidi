"""track the first successful iOS management readiness event

Revision ID: 7b8c9d0e1f2a
Revises: 6a7b8c9d0e1f
Create Date: 2026-08-11
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "7b8c9d0e1f2a"
down_revision: str | None = "6a7b8c9d0e1f"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "devices",
        sa.Column("management_ready_at", sa.DateTime(timezone=True), nullable=True),
    )
    # Existing managed iOS devices already completed enrollment in the legacy
    # schema. Preserve their effective warm-up boundary while leaving new
    # Authenticate rows NULL until TokenUpdate succeeds.
    op.execute(
        sa.text(
            "UPDATE devices "
            "SET management_ready_at = enrolled_at "
            "WHERE platform = 'ios' AND management_ready_at IS NULL"
        )
    )


def downgrade() -> None:
    op.drop_column("devices", "management_ready_at")
