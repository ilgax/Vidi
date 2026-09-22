"""Device-scoped normalized Media Activity thumbnails; no backfill."""

import sqlalchemy as sa
from alembic import op

revision = "d5e6f7a8b9c0"
down_revision = "c4d5e6f7a8b9"
branch_labels = None
depends_on = None


def upgrade() -> None:
    for column in ("artwork_sha256", "app_icon_sha256"):
        op.add_column("media_activities", sa.Column(column, sa.Text(), nullable=True))
        op.create_check_constraint(
            f"ck_media_activities_{column}",
            "media_activities",
            f"{column} IS NULL OR {column} ~ '^[0-9a-f]{{64}}$'",
        )
        op.create_index(
            f"ix_media_activities_device_{column}",
            "media_activities",
            ["device_id", column],
        )
    op.create_table(
        "media_activity_assets",
        sa.Column(
            "device_id",
            sa.UUID(),
            sa.ForeignKey("devices.id", ondelete="CASCADE"),
            primary_key=True,
        ),
        sa.Column("sha256", sa.Text(), primary_key=True),
        sa.Column("mime_type", sa.Text(), nullable=False),
        sa.Column("width", sa.Integer(), nullable=False),
        sa.Column("height", sa.Integer(), nullable=False),
        sa.Column("byte_size", sa.Integer(), nullable=False),
        sa.Column("body", sa.LargeBinary(), nullable=False),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            server_default=sa.func.now(),
            nullable=False,
        ),
        sa.CheckConstraint("sha256 ~ '^[0-9a-f]{64}$'", name="ck_media_assets_sha256"),
        sa.CheckConstraint(
            "mime_type IN ('image/jpeg', 'image/png')", name="ck_media_assets_mime"
        ),
        sa.CheckConstraint(
            "width BETWEEN 1 AND 160 AND height BETWEEN 1 AND 160",
            name="ck_media_assets_dimensions",
        ),
        sa.CheckConstraint(
            "byte_size BETWEEN 1 AND 262144 AND octet_length(body) = byte_size",
            name="ck_media_assets_size",
        ),
    )


def downgrade() -> None:
    op.drop_table("media_activity_assets")
    for column in ("artwork_sha256", "app_icon_sha256"):
        op.drop_index(f"ix_media_activities_device_{column}", "media_activities")
        op.drop_constraint(
            f"ck_media_activities_{column}", "media_activities", type_="check"
        )
        op.drop_column("media_activities", column)
