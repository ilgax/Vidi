"""add clustered browser-aware DNS activities

Revision ID: c1d2e3f4a5b6
Revises: b1c2d3e4f5a6
Create Date: 2026-08-27
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "c1d2e3f4a5b6"
down_revision: str | None = "b1c2d3e4f5a6"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    op.create_table(
        "browsing_activities",
        sa.Column("id", sa.BigInteger(), autoincrement=True, nullable=False),
        sa.Column("device_id", sa.UUID(), nullable=False),
        sa.Column("site", sa.Text(), nullable=False),
        sa.Column("classification", sa.Text(), nullable=False),
        sa.Column("confidence", sa.Integer(), nullable=False),
        sa.Column("foreground_package", sa.Text(), nullable=False),
        sa.Column("started_at", sa.DateTime(timezone=True), nullable=False),
        sa.Column(
            "last_observed_at",
            sa.DateTime(timezone=True),
            server_default=sa.text("now()"),
            nullable=False,
        ),
        sa.Column("dns_query_count", sa.Integer(), nullable=False),
        sa.CheckConstraint(
            "classification = 'browsing'", name="ck_browsing_activities_classification"
        ),
        sa.CheckConstraint(
            "confidence >= 80 AND confidence <= 100",
            name="ck_browsing_activities_confidence",
        ),
        sa.CheckConstraint(
            "dns_query_count >= 2", name="ck_browsing_activities_dns_query_count"
        ),
        sa.ForeignKeyConstraint(["device_id"], ["devices.id"], ondelete="CASCADE"),
        sa.PrimaryKeyConstraint("id"),
        sa.UniqueConstraint(
            "device_id",
            "site",
            "foreground_package",
            "started_at",
            name="uq_browsing_activities_cluster",
        ),
    )
    op.create_index(
        "ix_browsing_activities_device_started_at",
        "browsing_activities",
        ["device_id", "started_at"],
        unique=False,
    )
    op.create_index(
        "ix_browsing_activities_started_at",
        "browsing_activities",
        ["started_at"],
        unique=False,
    )


def downgrade() -> None:
    op.drop_index("ix_browsing_activities_started_at", table_name="browsing_activities")
    op.drop_index(
        "ix_browsing_activities_device_started_at", table_name="browsing_activities"
    )
    op.drop_table("browsing_activities")
