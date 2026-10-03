"""AI-assigned Media Activity categories and a title-free classification cache."""

import sqlalchemy as sa
from alembic import op

revision = "a1c2e3f4b5d6"
down_revision = "26ca6dffc2ef"
branch_labels = None
depends_on = None

CATEGORIES = (
    "'education', 'gaming', 'music', 'entertainment', "
    "'social', 'news', 'sports', 'other'"
)


def upgrade() -> None:
    op.add_column("media_activities", sa.Column("category", sa.Text(), nullable=True))
    op.add_column(
        "media_activities",
        sa.Column("category_confidence", sa.SmallInteger(), nullable=True),
    )
    op.add_column(
        "media_activities",
        sa.Column(
            "category_attempts",
            sa.SmallInteger(),
            server_default="0",
            nullable=False,
        ),
    )
    op.create_check_constraint(
        "ck_media_activities_category",
        "media_activities",
        f"category IS NULL OR category IN ({CATEGORIES})",
    )
    op.create_check_constraint(
        "ck_media_activities_category_confidence",
        "media_activities",
        "category_confidence IS NULL OR category_confidence BETWEEN 0 AND 100",
    )
    op.create_index(
        "ix_media_activities_uncategorized",
        "media_activities",
        ["created_at"],
        postgresql_where=sa.text("category IS NULL"),
    )
    op.create_table(
        "media_category_cache",
        # sha256 of the classifier input; never the title itself.
        sa.Column("input_sha256", sa.Text(), primary_key=True),
        sa.Column("category", sa.Text(), nullable=False),
        sa.Column("confidence", sa.SmallInteger(), nullable=False),
        sa.Column("model", sa.Text(), nullable=False),
        sa.Column(
            "created_at",
            sa.DateTime(timezone=True),
            server_default=sa.func.now(),
            nullable=False,
        ),
        sa.CheckConstraint(
            "input_sha256 ~ '^[0-9a-f]{64}$'", name="ck_media_category_cache_key"
        ),
        sa.CheckConstraint(
            f"category IN ({CATEGORIES})", name="ck_media_category_cache_category"
        ),
        sa.CheckConstraint(
            "confidence BETWEEN 0 AND 100", name="ck_media_category_cache_confidence"
        ),
    )


def downgrade() -> None:
    op.drop_table("media_category_cache")
    op.drop_index("ix_media_activities_uncategorized", "media_activities")
    op.drop_constraint(
        "ck_media_activities_category_confidence", "media_activities", type_="check"
    )
    op.drop_constraint("ck_media_activities_category", "media_activities", type_="check")
    op.drop_column("media_activities", "category_attempts")
    op.drop_column("media_activities", "category_confidence")
    op.drop_column("media_activities", "category")
