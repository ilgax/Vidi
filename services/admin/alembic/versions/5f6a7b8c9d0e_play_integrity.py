"""add server-derived Play Integrity state to devices

Revision ID: 5f6a7b8c9d0e
Revises: 4e5f6a7b8c9d
Create Date: 2026-08-08
"""

from collections.abc import Sequence

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

revision: str = "5f6a7b8c9d0e"
down_revision: str | None = "4e5f6a7b8c9d"
branch_labels: str | Sequence[str] | None = None
depends_on: str | Sequence[str] | None = None


def upgrade() -> None:
    # Server-derived Play Integrity trust state. Values: trusted | untrusted |
    # unavailable | unknown. NULL remains the unverified default so no
    # historical row is mislabeled before the first attempt.
    op.add_column(
        "devices",
        sa.Column(
            "integrity_state",
            sa.Text(),
            nullable=True,
        ),
    )
    # Normalized verdict snapshot (app recognition, device verdicts, version,
    # error category/message). Never stores the opaque Google token.
    op.add_column(
        "devices",
        sa.Column(
            "integrity_verdict_json",
            postgresql.JSONB(astext_type=sa.Text()),
            nullable=True,
        ),
    )
    op.add_column(
        "devices",
        sa.Column(
            "integrity_last_attempted_at",
            sa.DateTime(timezone=True),
            nullable=True,
        ),
    )
    op.add_column(
        "devices",
        sa.Column(
            "integrity_last_success_at",
            sa.DateTime(timezone=True),
            nullable=True,
        ),
    )
    op.add_column(
        "devices",
        sa.Column(
            "integrity_last_error_category",
            sa.Text(),
            nullable=True,
        ),
    )
    op.add_column(
        "devices",
        sa.Column(
            "integrity_last_error_message",
            sa.Text(),
            nullable=True,
        ),
    )


def downgrade() -> None:
    op.drop_column("devices", "integrity_last_error_message")
    op.drop_column("devices", "integrity_last_error_category")
    op.drop_column("devices", "integrity_last_success_at")
    op.drop_column("devices", "integrity_last_attempted_at")
    op.drop_column("devices", "integrity_verdict_json")
    op.drop_column("devices", "integrity_state")
