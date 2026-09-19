"""add Android media activity tables

Revision ID: b3c4d5e6f7a8
Revises: a2b3c4d5e6f7
Create Date: 2026-09-20
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "b3c4d5e6f7a8"
down_revision: str | None = "a2b3c4d5e6f7"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.create_table(
        "media_activities",
        sa.Column(
            "id",
            sa.UUID(),
            server_default=sa.text("gen_random_uuid()"),
            nullable=False,
        ),
        sa.Column("client_activity_id", sa.UUID(), nullable=False),
        sa.Column("device_id", sa.UUID(), nullable=False),
        sa.Column("package_name", sa.Text(), nullable=False),
        sa.Column("app_name", sa.Text(), nullable=False),
        sa.Column("title", sa.Text(), nullable=True),
        sa.Column("creator", sa.Text(), nullable=True),
        sa.Column("subtitle", sa.Text(), nullable=True),
        sa.Column("media_duration_ms", sa.BigInteger(), nullable=True),
        sa.Column("first_started_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column("last_ended_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column("observed_playing_ms", sa.BigInteger(), nullable=False),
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
        sa.CheckConstraint(
            "observed_playing_ms >= 0",
            name="ck_media_activities_observed_playing_ms",
        ),
        sa.CheckConstraint(
            "media_duration_ms IS NULL OR media_duration_ms >= 0",
            name="ck_media_activities_media_duration_ms",
        ),
        sa.CheckConstraint(
            "last_ended_at >= first_started_at",
            name="ck_media_activities_bounds",
        ),
        sa.ForeignKeyConstraint(["device_id"], ["devices.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
        sa.UniqueConstraint(
            "device_id",
            "client_activity_id",
            name="uq_media_activities_client_activity",
        ),
    )
    op.create_index(
        "ix_media_activities_device_first_started_at",
        "media_activities",
        ["device_id", "first_started_at"],
        unique=False,
    )
    op.create_index(
        "ix_media_activities_last_ended_at",
        "media_activities",
        ["last_ended_at"],
        unique=False,
    )

    op.create_table(
        "media_activity_intervals",
        sa.Column(
            "id",
            sa.UUID(),
            server_default=sa.text("gen_random_uuid()"),
            nullable=False,
        ),
        sa.Column("client_interval_id", sa.UUID(), nullable=False),
        sa.Column("media_activity_id", sa.UUID(), nullable=False),
        sa.Column("device_id", sa.UUID(), nullable=False),
        sa.Column("started_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column("ended_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column("played_ms", sa.BigInteger(), nullable=False),
        sa.Column("end_reason", sa.Text(), nullable=False),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.CheckConstraint(
            "played_ms >= 0",
            name="ck_media_activity_intervals_played_ms",
        ),
        sa.CheckConstraint(
            "ended_at > started_at",
            name="ck_media_activity_intervals_ordering",
        ),
        sa.CheckConstraint(
            "char_length(end_reason) BETWEEN 1 AND 32",
            name="ck_media_activity_intervals_end_reason",
        ),
        sa.ForeignKeyConstraint(
            ["media_activity_id"], ["media_activities.id"], ondelete="CASCADE"
        ),
        sa.ForeignKeyConstraint(["device_id"], ["devices.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
        sa.UniqueConstraint(
            "media_activity_id",
            "client_interval_id",
            name="uq_media_activity_intervals_client",
        ),
    )
    op.create_index(
        "ix_media_activity_intervals_media_activity_id",
        "media_activity_intervals",
        ["media_activity_id", "started_at"],
        unique=False,
    )
    op.create_index(
        "ix_media_activity_intervals_device_started_at",
        "media_activity_intervals",
        ["device_id", "started_at"],
        unique=False,
    )
    op.create_index(
        "ix_media_activity_intervals_ended_at",
        "media_activity_intervals",
        ["ended_at"],
        unique=False,
    )


def downgrade() -> None:
    op.drop_index(
        "ix_media_activity_intervals_ended_at", table_name="media_activity_intervals"
    )
    op.drop_index(
        "ix_media_activity_intervals_device_started_at",
        table_name="media_activity_intervals",
    )
    op.drop_index(
        "ix_media_activity_intervals_media_activity_id",
        table_name="media_activity_intervals",
    )
    op.drop_table("media_activity_intervals")
    op.drop_index("ix_media_activities_last_ended_at", table_name="media_activities")
    op.drop_index(
        "ix_media_activities_device_first_started_at", table_name="media_activities"
    )
    op.drop_table("media_activities")