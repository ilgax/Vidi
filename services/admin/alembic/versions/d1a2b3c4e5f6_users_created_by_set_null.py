"""change users.created_by FK from CASCADE to SET NULL

Revision ID: d1a2b3c4e5f6
Revises: c0f5e6d7a8b9
Create Date: 2026-06-28
"""

from alembic import op


revision = "d1a2b3c4e5f6"
down_revision = "c0f5e6d7a8b9"
branch_labels = None
depends_on = None


def upgrade() -> None:
    op.drop_constraint("users_created_by_fkey", "users", type_="foreignkey")
    op.create_foreign_key(
        "users_created_by_fkey",
        "users",
        "users",
        ["created_by"],
        ["id"],
        ondelete="SET NULL",
    )


def downgrade() -> None:
    op.drop_constraint("users_created_by_fkey", "users", type_="foreignkey")
    op.create_foreign_key(
        "users_created_by_fkey",
        "users",
        "users",
        ["created_by"],
        ["id"],
        ondelete="CASCADE",
    )
