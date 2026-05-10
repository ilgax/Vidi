"""update default grace period to 20 minutes

Revision ID: h9c4d5e6f7g8
Revises: g8b3c4d5e6f7
Create Date: 2026-05-08 22:00:00.000000

Raise the default grace_period_mins from 10 to 20 for Android compatibility.
Existing devices keep their current value; only new devices get the new default.
"""
from typing import Sequence, Union

from alembic import op

revision: str = "h9c4d5e6f7g8"
down_revision: Union[str, None] = "g8b3c4d5e6f7"
branch_labels: Union[str, Sequence[str], None] = None
depends_on: Union[str, Sequence[str], None] = None


def upgrade() -> None:
    op.execute("ALTER TABLE devices ALTER COLUMN grace_period_mins SET DEFAULT 20")


def downgrade() -> None:
    op.execute("ALTER TABLE devices ALTER COLUMN grace_period_mins SET DEFAULT 10")
