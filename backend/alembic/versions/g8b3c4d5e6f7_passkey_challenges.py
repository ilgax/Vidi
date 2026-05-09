"""add passkey_challenges table

Revision ID: g8b3c4d5e6f7
Revises: e7a2b3c4d5f6
Create Date: 2026-05-08 21:00:00.000000

Replace in-memory dicts for WebAuthn challenge storage with a persistent
DB table so passkey registration and authentication survive server restarts.
Challenges auto-expire after 5 minutes via expires_at column.
"""
from typing import Sequence, Union

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

revision: str = "g8b3c4d5e6f7"
down_revision: Union[str, None] = "e7a2b3c4d5f6"
branch_labels: Union[str, Sequence[str], None] = None
depends_on: Union[str, Sequence[str], None] = None


def upgrade() -> None:
    op.create_table(
        "passkey_challenges",
        sa.Column(
            "id",
            postgresql.UUID(as_uuid=True),
            server_default=sa.text("gen_random_uuid()"),
            nullable=False,
        ),
        sa.Column(
            "challenge_key",
            sa.Text(),
            nullable=False,
            comment="reg:{user_id} or auth:{session_key}",
        ),
        sa.Column("challenge", sa.LargeBinary(), nullable=False),
        sa.Column(
            "expires_at",
            sa.DateTime(timezone=True),
            nullable=False,
            comment="TTL-based expiry (5 min)",
        ),
        sa.PrimaryKeyConstraint("id"),
        sa.UniqueConstraint("challenge_key"),
    )


def downgrade() -> None:
    op.drop_table("passkey_challenges")
