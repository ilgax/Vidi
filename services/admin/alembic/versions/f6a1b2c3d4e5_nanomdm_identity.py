"""add identity_p12 to enrollment_tokens

Revision ID: f6a1b2c3d4e5
Revises: e5f6a1b2c3d4
Create Date: 2026-04-01 00:00:00.000000

Adds the per-device PKCS#12 identity certificate blob to enrollment_tokens.
Generated once at first profile download; reused on subsequent downloads of
the same token so the device always receives the same identity credential.
"""
from typing import Sequence, Union

import sqlalchemy as sa
from alembic import op

revision: str = "f6a1b2c3d4e5"
down_revision: Union[str, None] = "e5f6a1b2c3d4"
branch_labels: Union[str, Sequence[str], None] = None
depends_on: Union[str, Sequence[str], None] = None


def upgrade() -> None:
    op.add_column(
        "enrollment_tokens",
        sa.Column("identity_p12", sa.LargeBinary(), nullable=True),
    )


def downgrade() -> None:
    op.drop_column("enrollment_tokens", "identity_p12")
