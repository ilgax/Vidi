"""add per-teacher branding images

Revision ID: 26ca6dffc2ef
Revises: 73d1fa2b5e84
Create Date: 2026-10-01
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "26ca6dffc2ef"
down_revision: str | None = "73d1fa2b5e84"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.create_table(
        "teacher_branding",
        sa.Column("teacher_id", sa.UUID(), nullable=False),
        sa.Column("home_image_url", sa.Text(), nullable=True),
        sa.Column("lock_image_url", sa.Text(), nullable=True),
        sa.Column("app_block_image_url", sa.Text(), nullable=True),
        sa.Column("launcher_icon", sa.Text(), nullable=True),
        sa.Column(
            "updated_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.ForeignKeyConstraint(["teacher_id"], ["users.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("teacher_id"),
    )


def downgrade() -> None:
    op.drop_table("teacher_branding")
