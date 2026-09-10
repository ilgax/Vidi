"""Add management metadata to existing independent passkey credentials.

Revision ID: e3f4a5b6c7d8
Revises: d2e3f4a5b6c7
"""

import sqlalchemy as sa
from alembic import op
from sqlalchemy.dialects import postgresql

revision = "e3f4a5b6c7d8"
down_revision = "d2e3f4a5b6c7"
branch_labels = None
depends_on = None


def upgrade() -> None:
    # PostgreSQL constant defaults preserve every existing row and key byte.
    op.add_column(
        "passkey_credentials",
        sa.Column("name", sa.Text(), nullable=False, server_default="Passkey"),
    )
    op.add_column(
        "passkey_credentials",
        sa.Column(
            "transports",
            postgresql.ARRAY(sa.Text()),
            nullable=False,
            server_default="{}",
        ),
    )
    op.add_column(
        "passkey_credentials", sa.Column("device_type", sa.Text(), nullable=True)
    )
    op.add_column(
        "passkey_credentials", sa.Column("backed_up", sa.Boolean(), nullable=True)
    )
    op.add_column(
        "passkey_credentials",
        sa.Column("last_used_at", sa.DateTime(timezone=True), nullable=True),
    )


def downgrade() -> None:
    # Credentials, ownership, public keys and counters are never removed.
    for column in ("last_used_at", "backed_up", "device_type", "transports", "name"):
        op.drop_column("passkey_credentials", column)
