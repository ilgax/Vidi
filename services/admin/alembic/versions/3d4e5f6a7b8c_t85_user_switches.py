"""persist Android user-switch intervals and summaries

Revision ID: 3d4e5f6a7b8c
Revises: 2c3d4e5f6a7b
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "3d4e5f6a7b8c"
down_revision: str | None = "2c3d4e5f6a7b"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.add_column(
        "devices",
        sa.Column("android_user_state", sa.Text(), nullable=True),
    )
    op.add_column(
        "devices",
        sa.Column(
            "android_user_last_switch_at", sa.DateTime(timezone=True), nullable=True
        ),
    )
    op.add_column(
        "devices",
        sa.Column(
            "android_user_last_return_at", sa.DateTime(timezone=True), nullable=True
        ),
    )
    op.add_column(
        "devices",
        sa.Column(
            "android_user_last_reported_at", sa.DateTime(timezone=True), nullable=True
        ),
    )
    op.add_column(
        "devices",
        sa.Column("android_user_switch_dropped_count", sa.BigInteger(), nullable=True),
    )
    op.create_check_constraint(
        "ck_devices_android_user_state",
        "devices",
        "android_user_state IS NULL OR android_user_state IN ('foreground', 'background', 'unknown')",
    )
    op.create_check_constraint(
        "ck_devices_android_user_switch_dropped_count",
        "devices",
        "android_user_switch_dropped_count IS NULL OR android_user_switch_dropped_count >= 0",
    )

    op.create_table(
        "android_user_switch_events",
        sa.Column(
            "id", sa.UUID(), server_default=sa.text("gen_random_uuid()"), nullable=False
        ),
        sa.Column("device_id", sa.UUID(), nullable=False),
        sa.Column("client_event_id", sa.UUID(), nullable=False),
        sa.Column("background_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column("returned_at", sa.DateTime(timezone=True), nullable=True),
        sa.Column("duration_ms", sa.BigInteger(), nullable=True),
        sa.Column("source", sa.Text(), nullable=False),
        sa.Column(
            "first_reported_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.Column(
            "last_reported_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.ForeignKeyConstraint(["device_id"], ["devices.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
        sa.UniqueConstraint(
            "device_id",
            "client_event_id",
            name="uq_android_user_switch_event_client_id",
        ),
        sa.CheckConstraint(
            "returned_at IS NULL OR returned_at >= background_at",
            name="ck_android_user_switch_event_return_order",
        ),
        sa.CheckConstraint(
            "duration_ms IS NULL OR (duration_ms >= 0 AND duration_ms <= 315360000000)",
            name="ck_android_user_switch_event_duration",
        ),
        sa.CheckConstraint(
            "source IN ('broadcast', 'state_check')",
            name="ck_android_user_switch_event_source",
        ),
    )
    op.create_index(
        "ix_android_user_switch_events_device_background_at",
        "android_user_switch_events",
        ["device_id", sa.literal_column("background_at DESC")],
    )
    op.create_index(
        "ix_android_user_switch_events_retention",
        "android_user_switch_events",
        ["last_reported_at"],
        postgresql_where=sa.text("returned_at IS NOT NULL"),
    )
    op.create_index(
        "uq_alerts_open_android_user_switch_per_device",
        "alerts",
        ["device_id", "type"],
        unique=True,
        postgresql_where=sa.text(
            "resolved_at IS NULL AND type = 'android_user_switch'"
        ),
    )


def downgrade() -> None:
    op.drop_index("uq_alerts_open_android_user_switch_per_device", table_name="alerts")
    op.drop_index(
        "ix_android_user_switch_events_retention",
        table_name="android_user_switch_events",
    )
    op.drop_index(
        "ix_android_user_switch_events_device_background_at",
        table_name="android_user_switch_events",
    )
    op.drop_table("android_user_switch_events")
    op.drop_constraint(
        "ck_devices_android_user_switch_dropped_count", "devices", type_="check"
    )
    op.drop_constraint("ck_devices_android_user_state", "devices", type_="check")
    op.drop_column("devices", "android_user_switch_dropped_count")
    op.drop_column("devices", "android_user_last_reported_at")
    op.drop_column("devices", "android_user_last_return_at")
    op.drop_column("devices", "android_user_last_switch_at")
    op.drop_column("devices", "android_user_state")
