"""separate iOS bundle policies from Android package policies

Revision ID: 9c0d1e2f3a4b
Revises: a1b2c3d4e5f6
Create Date: 2026-08-14
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "9c0d1e2f3a4b"
down_revision: str | None = "a1b2c3d4e5f6"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    # Existing rows are Android policies. The platform participates in every
    # scope's unique key so an iOS bundle identifier can never collide with an
    # Android package merely because both use reverse-DNS-looking strings.
    op.add_column(
        "app_block_rules",
        sa.Column(
            "platform",
            sa.Text(),
            nullable=False,
            server_default=sa.text("'android'"),
        ),
    )
    op.create_check_constraint(
        "ck_app_block_rules_platform",
        "app_block_rules",
        "platform IN ('android', 'ios')",
    )

    op.drop_index("uq_app_block_rules_teacher", table_name="app_block_rules")
    op.drop_index("uq_app_block_rules_student", table_name="app_block_rules")
    op.drop_index("uq_app_block_rules_device", table_name="app_block_rules")
    op.create_index(
        "uq_app_block_rules_teacher",
        "app_block_rules",
        ["created_by", "platform", "package_name", "rule_type"],
        unique=True,
        postgresql_where=sa.text("student_id IS NULL AND device_id IS NULL"),
    )
    op.create_index(
        "uq_app_block_rules_student",
        "app_block_rules",
        ["created_by", "student_id", "platform", "package_name", "rule_type"],
        unique=True,
        postgresql_where=sa.text("student_id IS NOT NULL AND device_id IS NULL"),
    )
    op.create_index(
        "uq_app_block_rules_device",
        "app_block_rules",
        ["created_by", "device_id", "platform", "package_name", "rule_type"],
        unique=True,
        postgresql_where=sa.text("device_id IS NOT NULL"),
    )
    op.alter_column("app_block_rules", "platform", server_default=None)


def downgrade() -> None:
    op.drop_index("uq_app_block_rules_teacher", table_name="app_block_rules")
    op.drop_index("uq_app_block_rules_student", table_name="app_block_rules")
    op.drop_index("uq_app_block_rules_device", table_name="app_block_rules")
    op.create_index(
        "uq_app_block_rules_teacher",
        "app_block_rules",
        ["created_by", "package_name", "rule_type"],
        unique=True,
        postgresql_where=sa.text("student_id IS NULL AND device_id IS NULL"),
    )
    op.create_index(
        "uq_app_block_rules_student",
        "app_block_rules",
        ["created_by", "student_id", "package_name", "rule_type"],
        unique=True,
        postgresql_where=sa.text("student_id IS NOT NULL AND device_id IS NULL"),
    )
    op.create_index(
        "uq_app_block_rules_device",
        "app_block_rules",
        ["created_by", "device_id", "package_name", "rule_type"],
        unique=True,
        postgresql_where=sa.text("device_id IS NOT NULL"),
    )
    op.drop_constraint("ck_app_block_rules_platform", "app_block_rules")
    op.drop_column("app_block_rules", "platform")
