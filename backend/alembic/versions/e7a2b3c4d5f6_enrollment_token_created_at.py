"""add created_at to enrollment_tokens

Revision ID: e7a2b3c4d5f6
Revises: f6a1b2c3d4e5
Create Date: 2026-05-08 00:00:00.000000

Adds created_at column to enrollment_tokens to track when the token was
generated, separate from expires_at (which is created_at + 15 minutes).
Existing rows are backfilled using expires_at - 15 minutes.
"""
from typing import Sequence, Union

import sqlalchemy as sa
from alembic import op

revision: str = "e7a2b3c4d5f6"
down_revision: Union[str, None] = "f6a1b2c3d4e5"
branch_labels: Union[str, Sequence[str], None] = None
depends_on: Union[str, Sequence[str], None] = None


def upgrade() -> None:
    op.add_column(
        "enrollment_tokens",
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            nullable=True,
        ),
    )
    # Backfill: assume tokens were created 15 minutes before they expire
    op.execute(
        "UPDATE enrollment_tokens SET created_at = expires_at - INTERVAL '15 minutes'"
    )
    op.alter_column("enrollment_tokens", "created_at", nullable=False)


def downgrade() -> None:
    op.drop_column("enrollment_tokens", "created_at")
