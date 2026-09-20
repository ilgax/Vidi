"""add device media enrollment generation

Revision ID: c4d5e6f7a8b9
Revises: b3c4d5e6f7a8
Create Date: 2026-09-20
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op

revision: str = "c4d5e6f7a8b9"
down_revision: str | None = "b3c4d5e6f7a8"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    # Server-generated enrollment instance identifier. A volatile default
    # backfills every existing device with its own unique value, so older
    # enrollments remain valid and the next enrollment/reactivation rotates it.
    op.add_column(
        "devices",
        sa.Column(
            "media_enrollment_generation",
            sa.UUID(),
            server_default=sa.text("gen_random_uuid()"),
            nullable=False,
        ),
    )


def downgrade() -> None:
    op.drop_column("devices", "media_enrollment_generation")