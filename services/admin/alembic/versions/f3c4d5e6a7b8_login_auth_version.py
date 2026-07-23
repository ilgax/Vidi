"""enforce login identity and token auth versions

Revision ID: f3c4d5e6a7b8
Revises: e2b3c4d5f6a7
Create Date: 2026-07-16
"""

from alembic import op
import sqlalchemy as sa


revision = "f3c4d5e6a7b8"
down_revision = "e2b3c4d5f6a7"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.add_column(
        "users",
        sa.Column("auth_version", sa.Integer(), server_default="0", nullable=False),
    )
    op.execute(
        """
        UPDATE users
        SET name = btrim(name)
        WHERE role IN ('dev', 'teacher') AND name IS NOT NULL
        """
    )
    op.execute(
        """
        CREATE UNIQUE INDEX uq_users_active_login_name
        ON users (lower(name))
        WHERE role IN ('dev', 'teacher') AND is_active = true
        """
    )


def downgrade() -> None:
    op.drop_index("uq_users_active_login_name", table_name="users")
    op.drop_column("users", "auth_version")
