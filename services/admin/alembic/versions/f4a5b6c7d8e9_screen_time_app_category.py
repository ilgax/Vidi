"""Store Android app category metadata with screen-time entries.

Revision ID: f4a5b6c7d8e9
Revises: e3f4a5b6c7d8
"""

import sqlalchemy as sa
from alembic import op

revision = "f4a5b6c7d8e9"
down_revision = "e3f4a5b6c7d8"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.add_column(
        "screen_time_entries", sa.Column("app_category", sa.Integer(), nullable=True)
    )
    op.create_check_constraint(
        "ck_screen_time_entries_app_category",
        "screen_time_entries",
        "app_category IS NULL OR app_category BETWEEN 0 AND 255",
    )


def downgrade() -> None:
    op.drop_constraint(
        "ck_screen_time_entries_app_category", "screen_time_entries", type_="check"
    )
    op.drop_column("screen_time_entries", "app_category")
