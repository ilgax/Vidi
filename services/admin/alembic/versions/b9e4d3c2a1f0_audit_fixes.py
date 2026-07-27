"""audit_fixes

Revision ID: b9e4d3c2a1f0
Revises: a8f3c2e1d0b9
Create Date: 2026-05-26 19:27:00.000000

"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

# revision identifiers, used by Alembic.
revision: str = "b9e4d3c2a1f0"
down_revision: str | None = "a8f3c2e1d0b9"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    # 1. Create audit_events
    op.create_table(
        "audit_events",
        sa.Column(
            "id", sa.UUID(), server_default=sa.text("gen_random_uuid()"), nullable=False
        ),
        sa.Column("actor_id", sa.Text(), nullable=False),
        sa.Column("actor_role", sa.Text(), nullable=False),
        sa.Column("action", sa.Text(), nullable=False),
        sa.Column("target_type", sa.Text(), nullable=True),
        sa.Column("target_id", sa.Text(), nullable=True),
        sa.Column("details", sa.Text(), nullable=True),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.PrimaryKeyConstraint("id"),
    )

    # 2. Create passkey_challenges
    op.create_table(
        "passkey_challenges",
        sa.Column(
            "id", sa.UUID(), server_default=sa.text("gen_random_uuid()"), nullable=False
        ),
        sa.Column("challenge_key", sa.Text(), nullable=False),
        sa.Column("challenge", sa.LargeBinary(), nullable=False),
        sa.Column("expires_at", sa.DateTime(timezone=True), nullable=False),
        sa.PrimaryKeyConstraint("id"),
        sa.UniqueConstraint("challenge_key"),
    )

    # 3. Drop existing FKs and recreate with CASCADE
    fks_to_recreate = [
        ("users", "users_created_by_fkey", "created_by", "users", "id"),
        ("block_rules", "block_rules_student_id_fkey", "student_id", "users", "id"),
        ("block_rules", "block_rules_created_by_fkey", "created_by", "users", "id"),
        ("devices", "devices_student_id_fkey", "student_id", "users", "id"),
        (
            "passkey_credentials",
            "passkey_credentials_user_id_fkey",
            "user_id",
            "users",
            "id",
        ),
        ("schedules", "schedules_student_id_fkey", "student_id", "users", "id"),
        ("alerts", "alerts_device_id_fkey", "device_id", "devices", "id"),
        ("dns_logs", "dns_logs_device_id_fkey", "device_id", "devices", "id"),
        (
            "enrollment_tokens",
            "enrollment_tokens_student_id_fkey",
            "student_id",
            "users",
            "id",
        ),
        (
            "enrollment_tokens",
            "enrollment_tokens_created_by_fkey",
            "created_by",
            "users",
            "id",
        ),
        (
            "enrollment_tokens",
            "enrollment_tokens_device_id_fkey",
            "device_id",
            "devices",
            "id",
        ),
    ]

    for table, fk_name, local_col, ref_table, ref_col in fks_to_recreate:
        op.drop_constraint(fk_name, table, type_="foreignkey")
        op.create_foreign_key(
            fk_name, table, ref_table, [local_col], [ref_col], ondelete="CASCADE"
        )

    # 4. Create missing indexes
    op.create_index(
        op.f("ix_passkey_credentials_user_id"),
        "passkey_credentials",
        ["user_id"],
        unique=False,
    )
    op.create_index(
        op.f("ix_schedules_student_id"), "schedules", ["student_id"], unique=False
    )
    op.create_index(
        op.f("ix_enrollment_tokens_student_id"),
        "enrollment_tokens",
        ["student_id"],
        unique=False,
    )
    op.create_index(
        op.f("ix_enrollment_tokens_device_id"),
        "enrollment_tokens",
        ["device_id"],
        unique=False,
    )

    # 5. TimescaleDB chunk interval fix
    op.execute("SELECT set_chunk_time_interval('dns_logs', INTERVAL '1 day')")


def downgrade() -> None:
    # Restore the default chunk interval used by the initial hypertable.
    op.execute("SELECT set_chunk_time_interval('dns_logs', INTERVAL '7 days')")

    op.drop_index(
        op.f("ix_enrollment_tokens_device_id"),
        table_name="enrollment_tokens",
    )
    op.drop_index(
        op.f("ix_enrollment_tokens_student_id"),
        table_name="enrollment_tokens",
    )
    op.drop_index(op.f("ix_schedules_student_id"), table_name="schedules")
    op.drop_index(
        op.f("ix_passkey_credentials_user_id"),
        table_name="passkey_credentials",
    )

    fks_to_restore = [
        ("users", "users_created_by_fkey", "created_by", "users", "id"),
        ("block_rules", "block_rules_student_id_fkey", "student_id", "users", "id"),
        ("block_rules", "block_rules_created_by_fkey", "created_by", "users", "id"),
        ("devices", "devices_student_id_fkey", "student_id", "users", "id"),
        (
            "passkey_credentials",
            "passkey_credentials_user_id_fkey",
            "user_id",
            "users",
            "id",
        ),
        ("schedules", "schedules_student_id_fkey", "student_id", "users", "id"),
        ("alerts", "alerts_device_id_fkey", "device_id", "devices", "id"),
        ("dns_logs", "dns_logs_device_id_fkey", "device_id", "devices", "id"),
        (
            "enrollment_tokens",
            "enrollment_tokens_student_id_fkey",
            "student_id",
            "users",
            "id",
        ),
        (
            "enrollment_tokens",
            "enrollment_tokens_created_by_fkey",
            "created_by",
            "users",
            "id",
        ),
        (
            "enrollment_tokens",
            "enrollment_tokens_device_id_fkey",
            "device_id",
            "devices",
            "id",
        ),
    ]
    for table, fk_name, local_col, ref_table, ref_col in fks_to_restore:
        op.drop_constraint(fk_name, table, type_="foreignkey")
        op.create_foreign_key(
            fk_name,
            table,
            ref_table,
            [local_col],
            [ref_col],
        )

    op.drop_table("passkey_challenges")
    op.drop_table("audit_events")
