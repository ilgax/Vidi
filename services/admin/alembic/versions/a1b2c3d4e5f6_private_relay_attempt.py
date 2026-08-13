"""track observed iCloud Private Relay bootstrap attempts

Revision ID: a1b2c3d4e5f6
Revises: 9b0c1d2e3f4a
Create Date: 2026-08-13
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "a1b2c3d4e5f6"
down_revision: str | None = "9b0c1d2e3f4a"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    # This is evidence only of an observed bootstrap query, not of the
    # device's current Private Relay setting. Historical rows remain unknown.
    op.add_column(
        "devices",
        sa.Column(
            "last_private_relay_attempt_at",
            sa.DateTime(timezone=True),
            nullable=True,
        ),
    )


def downgrade() -> None:
    op.drop_column("devices", "last_private_relay_attempt_at")
