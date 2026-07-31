"""add Android protection health and revisioned lock state

Revision ID: 1b2c3d4e5f6a
Revises: 0a1b2c3d4e5f
Create Date: 2026-07-31
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

revision: str = "1b2c3d4e5f6a"
down_revision: str | None = "0a1b2c3d4e5f"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "devices",
        sa.Column(
            "protection_health", postgresql.JSONB(astext_type=sa.Text()), nullable=True
        ),
    )
    op.add_column(
        "devices",
        sa.Column(
            "protection_health_reported_at", sa.DateTime(timezone=True), nullable=True
        ),
    )
    op.add_column("devices", sa.Column("lock_message", sa.Text(), nullable=True))
    op.add_column("devices", sa.Column("lock_image_url", sa.Text(), nullable=True))
    op.add_column(
        "devices",
        sa.Column("lock_revision", sa.BigInteger(), server_default="0", nullable=False),
    )
    op.create_index(
        "uq_alerts_open_protection_per_device",
        "alerts",
        ["device_id", "type"],
        unique=True,
        postgresql_where=sa.text(
            "resolved_at IS NULL AND type = 'protection_degraded'"
        ),
    )


def downgrade() -> None:
    op.drop_index("uq_alerts_open_protection_per_device", table_name="alerts")
    op.drop_column("devices", "lock_revision")
    op.drop_column("devices", "lock_image_url")
    op.drop_column("devices", "lock_message")
    op.drop_column("devices", "protection_health_reported_at")
    op.drop_column("devices", "protection_health")
