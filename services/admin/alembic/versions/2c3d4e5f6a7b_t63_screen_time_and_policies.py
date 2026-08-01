"""add T63 screen-time and DNS policy persistence

Revision ID: 2c3d4e5f6a7b
Revises: 1b2c3d4e5f6a
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

revision: str = "2c3d4e5f6a7b"
down_revision: str | None = "1b2c3d4e5f6a"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "block_rules",
        sa.Column(
            "action", sa.Text(), server_default=sa.text("'block'"), nullable=False
        ),
    )
    op.create_check_constraint(
        "ck_block_rules_action", "block_rules", "action IN ('block', 'allow')"
    )
    # Normalize legacy host suffixes before enforcing the same-scope rule.
    op.execute(
        """
        UPDATE block_rules
        SET domain = lower(regexp_replace(btrim(domain), '\\.$', ''))
        WHERE domain IS NOT NULL
        """
    )
    # Keep the newest row before adding the same-scope uniqueness indexes.
    op.execute(
        """
        DELETE FROM block_rules older
        USING block_rules newer
        WHERE (newer.created_at, newer.id) > (older.created_at, older.id)
          AND older.created_by = newer.created_by
          AND older.domain = newer.domain
          AND older.student_id IS NOT DISTINCT FROM newer.student_id
        """
    )
    op.create_index(
        "uq_block_rules_teacher_global_domain",
        "block_rules",
        ["created_by", "domain"],
        unique=True,
        postgresql_where=sa.text("student_id IS NULL"),
    )
    op.create_index(
        "uq_block_rules_teacher_student_domain",
        "block_rules",
        ["created_by", "student_id", "domain"],
        unique=True,
        postgresql_where=sa.text("student_id IS NOT NULL"),
    )

    op.add_column("dns_logs", sa.Column("block_reason", sa.Text(), nullable=True))
    op.add_column(
        "dns_logs",
        sa.Column(
            "block_categories", postgresql.JSONB(astext_type=sa.Text()), nullable=True
        ),
    )
    op.add_column(
        "dns_log_receipts", sa.Column("block_reason", sa.Text(), nullable=True)
    )
    op.add_column(
        "dns_log_receipts",
        sa.Column(
            "block_categories", postgresql.JSONB(astext_type=sa.Text()), nullable=True
        ),
    )

    op.create_table(
        "screen_time_requests",
        sa.Column(
            "id", sa.UUID(), server_default=sa.text("gen_random_uuid()"), nullable=False
        ),
        sa.Column("device_id", sa.UUID(), nullable=False),
        sa.Column("requested_by", sa.UUID(), nullable=False),
        sa.Column(
            "status", sa.Text(), server_default=sa.text("'pending'"), nullable=False
        ),
        sa.Column(
            "requested_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.Column("expires_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column("range_start", sa.DateTime(timezone=True), nullable=False),
        sa.Column("range_end", sa.DateTime(timezone=True), nullable=False),
        sa.Column("completed_at", sa.DateTime(timezone=True), nullable=True),
        sa.Column("failure_code", sa.Text(), nullable=True),
        sa.Column("captured_at", sa.DateTime(timezone=True), nullable=True),
        sa.Column("device_timezone", sa.Text(), nullable=True),
        sa.Column("total_foreground_ms", sa.BigInteger(), nullable=True),
        sa.ForeignKeyConstraint(["device_id"], ["devices.id"], ondelete="CASCADE"),
        sa.ForeignKeyConstraint(["requested_by"], ["users.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
        sa.CheckConstraint(
            "status IN ('pending', 'completed', 'permission_denied', 'failed', 'expired')",
            name="ck_screen_time_requests_status",
        ),
        sa.CheckConstraint(
            "range_end >= range_start",
            name="ck_screen_time_requests_range_order",
        ),
        sa.CheckConstraint(
            "total_foreground_ms IS NULL OR total_foreground_ms >= 0",
            name="ck_screen_time_requests_total_foreground_ms",
        ),
        sa.CheckConstraint(
            "status <> 'completed' OR (completed_at IS NOT NULL AND total_foreground_ms IS NOT NULL)",
            name="ck_screen_time_requests_completed_fields",
        ),
    )
    op.create_index(
        "ix_screen_time_requests_device_status_expires",
        "screen_time_requests",
        ["device_id", "status", "expires_at"],
    )
    op.create_index(
        "uq_screen_time_requests_pending_device",
        "screen_time_requests",
        ["device_id"],
        unique=True,
        postgresql_where=sa.text("status = 'pending'"),
    )
    op.create_table(
        "screen_time_entries",
        sa.Column("request_id", sa.UUID(), nullable=False),
        sa.Column("package_name", sa.Text(), nullable=False),
        sa.Column("app_label", sa.Text(), nullable=True),
        sa.Column("foreground_ms", sa.BigInteger(), nullable=False),
        sa.ForeignKeyConstraint(
            ["request_id"], ["screen_time_requests.id"], ondelete="CASCADE"
        ),
        sa.PrimaryKeyConstraint("request_id", "package_name"),
        sa.CheckConstraint(
            "foreground_ms > 0", name="ck_screen_time_entries_foreground_ms"
        ),
    )

    op.create_table(
        "category_policies",
        sa.Column(
            "id", sa.UUID(), server_default=sa.text("gen_random_uuid()"), nullable=False
        ),
        sa.Column("category", sa.Text(), nullable=False),
        sa.Column("created_by", sa.UUID(), nullable=False),
        sa.Column("student_id", sa.UUID(), nullable=True),
        sa.Column(
            "enabled", sa.Boolean(), server_default=sa.text("false"), nullable=False
        ),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.Column(
            "updated_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.ForeignKeyConstraint(["created_by"], ["users.id"], ondelete="CASCADE"),
        sa.ForeignKeyConstraint(["student_id"], ["users.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
        sa.CheckConstraint(
            "category IN ('abuse', 'crypto', 'fraud', 'malware', 'phishing', 'ransomware', 'redirect', 'scam', 'drugs', 'gambling', 'piracy', 'porn', 'torrent', 'facebook', 'tiktok', 'twitter', 'ads', 'tracking')",
            name="ck_category_policies_category",
        ),
    )
    op.create_index(
        "uq_category_policies_teacher_student_category",
        "category_policies",
        ["created_by", "student_id", "category"],
        unique=True,
        postgresql_where=sa.text("student_id IS NOT NULL"),
    )
    op.create_index(
        "uq_category_policies_teacher_global_category",
        "category_policies",
        ["created_by", "category"],
        unique=True,
        postgresql_where=sa.text("student_id IS NULL"),
    )


def downgrade() -> None:
    op.drop_index(
        "uq_category_policies_teacher_global_category", table_name="category_policies"
    )
    op.drop_index(
        "uq_category_policies_teacher_student_category", table_name="category_policies"
    )
    op.drop_table("category_policies")
    op.drop_table("screen_time_entries")
    op.drop_index(
        "uq_screen_time_requests_pending_device", table_name="screen_time_requests"
    )
    op.drop_index(
        "ix_screen_time_requests_device_status_expires",
        table_name="screen_time_requests",
    )
    op.drop_table("screen_time_requests")
    op.drop_column("dns_log_receipts", "block_categories")
    op.drop_column("dns_log_receipts", "block_reason")
    op.drop_column("dns_logs", "block_categories")
    op.drop_column("dns_logs", "block_reason")
    op.drop_index("uq_block_rules_teacher_student_domain", table_name="block_rules")
    op.drop_index("uq_block_rules_teacher_global_domain", table_name="block_rules")
    op.drop_constraint("ck_block_rules_action", "block_rules", type_="check")
    op.drop_column("block_rules", "action")
