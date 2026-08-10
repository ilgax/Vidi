"""add Android app-blocking policies and attempt queue

Revision ID: 6a7b8c9d0e1f
Revises: 5f6a7b8c9d0e
Create Date: 2026-08-11
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

revision: str = "6a7b8c9d0e1f"
down_revision: str | None = "5f6a7b8c9d0e"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "devices",
        sa.Column(
            "app_block_policy_revision",
            sa.BigInteger(),
            nullable=False,
            server_default=sa.text("0"),
        ),
    )

    op.create_table(
        "app_block_rules",
        sa.Column(
            "id",
            postgresql.UUID(as_uuid=True),
            nullable=False,
            server_default=sa.text("gen_random_uuid()"),
        ),
        sa.Column("package_name", sa.Text(), nullable=False),
        sa.Column("rule_type", sa.Text(), nullable=False),
        sa.Column(
            "mode", sa.Text(), nullable=False, server_default=sa.text("'configured'")
        ),
        sa.Column("config", postgresql.JSONB(astext_type=sa.Text()), nullable=True),
        sa.Column("app_label", sa.Text(), nullable=True),
        sa.Column("created_by", postgresql.UUID(as_uuid=True), nullable=False),
        sa.Column("student_id", postgresql.UUID(as_uuid=True), nullable=True),
        sa.Column("device_id", postgresql.UUID(as_uuid=True), nullable=True),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            nullable=False,
            server_default=sa.func.now(),
        ),
        sa.Column(
            "updated_at",
            sa.DateTime(timezone=True),
            nullable=False,
            server_default=sa.func.now(),
        ),
        sa.CheckConstraint(
            "rule_type IN ('always_block', 'temporary_block', 'daily_allowance', 'weekly_allowance', 'curfew')",
            name="ck_app_block_rules_type",
        ),
        sa.CheckConstraint(
            "mode IN ('inherit', 'disabled', 'configured')",
            name="ck_app_block_rules_mode",
        ),
        sa.CheckConstraint(
            "(student_id IS NULL AND device_id IS NULL) OR "
            "(student_id IS NOT NULL AND device_id IS NULL) OR "
            "(student_id IS NOT NULL AND device_id IS NOT NULL)",
            name="ck_app_block_rules_scope",
        ),
        sa.ForeignKeyConstraint(["created_by"], ["users.id"], ondelete="CASCADE"),
        sa.ForeignKeyConstraint(["student_id"], ["users.id"], ondelete="CASCADE"),
        sa.ForeignKeyConstraint(["device_id"], ["devices.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
    )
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
    op.create_index("ix_app_block_rules_student", "app_block_rules", ["student_id"])
    op.create_index("ix_app_block_rules_device", "app_block_rules", ["device_id"])

    op.create_table(
        "app_block_attempts",
        sa.Column(
            "id",
            postgresql.UUID(as_uuid=True),
            nullable=False,
            server_default=sa.text("gen_random_uuid()"),
        ),
        sa.Column("client_event_id", postgresql.UUID(as_uuid=True), nullable=False),
        sa.Column("device_id", postgresql.UUID(as_uuid=True), nullable=False),
        sa.Column("package_name", sa.Text(), nullable=False),
        sa.Column("app_label", sa.Text(), nullable=True),
        sa.Column("reason", sa.Text(), nullable=False),
        sa.Column("attempted_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            nullable=False,
            server_default=sa.func.now(),
        ),
        sa.ForeignKeyConstraint(["device_id"], ["devices.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
        sa.UniqueConstraint(
            "device_id", "client_event_id", name="uq_app_block_attempts_client_event"
        ),
    )
    op.create_index(
        "ix_app_block_attempts_device_attempted",
        "app_block_attempts",
        ["device_id", "attempted_at"],
    )


def downgrade() -> None:
    op.drop_index(
        "ix_app_block_attempts_device_attempted", table_name="app_block_attempts"
    )
    op.drop_table("app_block_attempts")
    op.drop_index("ix_app_block_rules_device", table_name="app_block_rules")
    op.drop_index("ix_app_block_rules_student", table_name="app_block_rules")
    op.drop_index("uq_app_block_rules_device", table_name="app_block_rules")
    op.drop_index("uq_app_block_rules_student", table_name="app_block_rules")
    op.drop_index("uq_app_block_rules_teacher", table_name="app_block_rules")
    op.drop_table("app_block_rules")
    op.drop_column("devices", "app_block_policy_revision")
