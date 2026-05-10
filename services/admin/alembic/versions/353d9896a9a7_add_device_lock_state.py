"""add device lock state

Revision ID: 353d9896a9a7
Revises: 2bbfb3315403
Create Date: 2026-05-10 23:05:00.000000

"""
from typing import Sequence, Optional
from alembic import op
import sqlalchemy as sa

# revision identifiers, used by Alembic.
revision: str = '353d9896a9a7'
down_revision: Optional[str] = '2bbfb3315403'
branch_labels: Optional[Sequence[str]] = None
depends_on: Optional[Sequence[str]] = None

def upgrade() -> None:
    # Add locked_until column to devices
    # NULL = not locked
    # Future timestamp = locked until that time
    # Max timestamp (e.g. 9999-12-31) = locked indefinitely
    op.add_column('devices', sa.Column('locked_until', sa.DateTime(timezone=True), nullable=True))

def downgrade() -> None:
    op.drop_column('devices', 'locked_until')
