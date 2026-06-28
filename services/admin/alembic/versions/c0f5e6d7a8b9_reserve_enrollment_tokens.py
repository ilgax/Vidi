"""reserve enrollment tokens before MDM authentication

Revision ID: c0f5e6d7a8b9
Revises: b9e4d3c2a1f0
Create Date: 2026-06-27
"""

from alembic import op
import sqlalchemy as sa


revision = "c0f5e6d7a8b9"
down_revision = "b9e4d3c2a1f0"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.add_column(
        "enrollment_tokens",
        sa.Column("reserved_at", sa.DateTime(timezone=True), nullable=True),
    )
    op.create_index(
        "uq_enrollment_tokens_pre_device_id",
        "enrollment_tokens",
        ["pre_device_id"],
        unique=True,
    )


def downgrade() -> None:
    op.drop_index("uq_enrollment_tokens_pre_device_id", table_name="enrollment_tokens")
    op.drop_column("enrollment_tokens", "reserved_at")
